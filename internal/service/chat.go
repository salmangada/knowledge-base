package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

type ChatService struct {
	searchSvc   *SearchService
	rerankSvc   *RerankService
	llmClients  map[llm.Provider]llm.Client
	messageRepo repository.MessageRepository
	sessionRepo repository.SessionRepository
	config      *config.Config
}

func NewChatService(
	searchSvc *SearchService,
	rerankSvc *RerankService,
	llmClients map[llm.Provider]llm.Client,
	messageRepo repository.MessageRepository,
	sessionRepo repository.SessionRepository,
	cfg *config.Config,
) *ChatService {
	return &ChatService{
		searchSvc:   searchSvc,
		rerankSvc:   rerankSvc,
		llmClients:  llmClients,
		messageRepo: messageRepo,
		sessionRepo: sessionRepo,
		config:      cfg,
	}
}

type ChatRequest struct {
	SessionID        string   `json:"session_id"`
	Query            string   `json:"query"`
	KnowledgeBaseIDs []string `json:"knowledge_base_ids"`
	Model            string   `json:"model,omitempty"`
	Provider         string   `json:"provider,omitempty"`
}

type chatPipelineContext struct {
	request        *ChatRequest
	userID         string
	history        []llm.Message
	rewrittenQuery string
	searchResults  []*vectorstore.SearchResult
	rerankResults  []*vectorstore.SearchResult
	finalContext   string
	response       strings.Builder
	eventBus       *event.EventBus
}

func (s *ChatService) StreamChat(ctx context.Context, req *ChatRequest, userID string, eventBus *event.EventBus) error {
	pCtx := &chatPipelineContext{
		request:  req,
		userID:   userID,
		eventBus: eventBus,
	}

	// Stage 1: Load conversation history
	if err := s.loadHistory(ctx, pCtx); err != nil {
		return fmt.Errorf("load history: %w", err)
	}

	// Stage 2: Rewrite query for context resolution
	if err := s.rewriteQuery(ctx, pCtx); err != nil {
		log.Printf("Query rewrite failed (using original): %v", err)
		pCtx.rewrittenQuery = req.Query
	}

	// Stage 3: Hybrid search (vector + graph)
	if len(req.KnowledgeBaseIDs) > 0 {
		if err := s.search(ctx, pCtx); err != nil {
			log.Printf("Search failed: %v", err)
		}
	}

	// Stage 4: Rerank results
	if len(pCtx.searchResults) > 0 && s.config.Conversation.EnableRerank {
		if err := s.rerank(ctx, pCtx); err != nil {
			log.Printf("Rerank failed (using original order): %v", err)
			pCtx.rerankResults = pCtx.searchResults
		}
	} else {
		pCtx.rerankResults = pCtx.searchResults
	}

	// Stage 5: Filter top-K
	s.filterTopK(pCtx)

	// Emit references
	if len(pCtx.rerankResults) > 0 {
		refs := make([]event.ReferenceItem, 0, len(pCtx.rerankResults))
		for _, r := range pCtx.rerankResults {
			refs = append(refs, event.ReferenceItem{
				Content:    truncate(r.Content, 200),
				DocumentID: r.DocumentID,
				ChunkID:    r.ChunkID,
				Score:      r.Score,
			})
		}
		eventBus.Emit(ctx, event.Event{
			Type: event.EventReferences,
			Data: event.ReferenceData{References: refs},
		})
	}

	// Stage 6: Format context
	s.formatContext(pCtx)

	// Stage 7: Stream LLM response
	if err := s.streamGenerate(ctx, pCtx); err != nil {
		return fmt.Errorf("generate: %w", err)
	}

	// Stage 8: Save messages (use background context to avoid cancellation)
	if err := s.saveMessages(context.Background(), pCtx); err != nil {
		log.Printf("Failed to save messages: %v", err)
	}

	return nil
}

func (s *ChatService) loadHistory(ctx context.Context, pCtx *chatPipelineContext) error {
	maxRounds := s.config.Conversation.MaxRounds
	if maxRounds <= 0 {
		maxRounds = 5
	}

	messages, err := s.messageRepo.GetRecentBySession(ctx, pCtx.request.SessionID, maxRounds*2)
	if err != nil {
		return err
	}

	pCtx.history = make([]llm.Message, 0, len(messages))
	for _, msg := range messages {
		pCtx.history = append(pCtx.history, llm.Message{
			Role:    string(msg.Role),
			Content: msg.Content,
		})
	}

	return nil
}

func (s *ChatService) rewriteQuery(ctx context.Context, pCtx *chatPipelineContext) error {
	if !s.config.Conversation.EnableRewrite || len(pCtx.history) == 0 {
		pCtx.rewrittenQuery = pCtx.request.Query
		return nil
	}

	// Build history string
	var historyBuilder strings.Builder
	for _, msg := range pCtx.history {
		role := "User"
		if msg.Role == "assistant" {
			role = "Assistant"
		}
		historyBuilder.WriteString(fmt.Sprintf("%s: %s\n", role, msg.Content))
	}

	prompt := s.config.Prompts.Rewrite
	prompt = strings.Replace(prompt, "{{.History}}", historyBuilder.String(), 1)
	prompt = strings.Replace(prompt, "{{.Question}}", pCtx.request.Query, 1)

	llmClient := s.getLLMClient(pCtx.request.Provider)
	if llmClient == nil {
		return fmt.Errorf("no LLM client available")
	}
	resp, err := llmClient.Chat(ctx, []llm.Message{
		{Role: "user", Content: prompt},
	}, llm.Options{Temperature: 0.1, MaxTokens: 256})
	if err != nil {
		return err
	}

	rewritten := strings.TrimSpace(resp)
	if rewritten != "" {
		pCtx.rewrittenQuery = rewritten
		log.Printf("Query rewritten: %q -> %q", pCtx.request.Query, rewritten)
	} else {
		pCtx.rewrittenQuery = pCtx.request.Query
	}

	return nil
}

func (s *ChatService) search(ctx context.Context, pCtx *chatPipelineContext) error {
	query := pCtx.rewrittenQuery
	topK := s.config.Conversation.EmbeddingTopK

	results, err := s.searchSvc.HybridSearch(ctx, query, pCtx.request.KnowledgeBaseIDs, topK)
	if err != nil {
		return err
	}

	pCtx.searchResults = results
	log.Printf("Search returned %d results for query: %q", len(results), query)
	return nil
}

func (s *ChatService) rerank(ctx context.Context, pCtx *chatPipelineContext) error {
	query := pCtx.rewrittenQuery
	reranked, err := s.rerankSvc.Rerank(ctx, query, pCtx.searchResults)
	if err != nil {
		return err
	}
	pCtx.rerankResults = reranked
	log.Printf("Rerank: %d -> %d results", len(pCtx.searchResults), len(reranked))
	return nil
}

func (s *ChatService) filterTopK(pCtx *chatPipelineContext) {
	topK := s.config.Conversation.RerankTopK
	if topK <= 0 {
		topK = 5
	}
	if len(pCtx.rerankResults) > topK {
		pCtx.rerankResults = pCtx.rerankResults[:topK]
	}
}

func (s *ChatService) formatContext(pCtx *chatPipelineContext) {
	if len(pCtx.rerankResults) == 0 {
		pCtx.finalContext = ""
		return
	}

	var contextBuilder strings.Builder
	for i, r := range pCtx.rerankResults {
		contextBuilder.WriteString(fmt.Sprintf("--- Source %d (score: %.2f) ---\n", i+1, r.Score))
		contextBuilder.WriteString(r.Content)
		contextBuilder.WriteString("\n\n")
	}

	template := s.config.Prompts.ContextTemplate
	template = strings.Replace(template, "{{.Context}}", contextBuilder.String(), 1)
	template = strings.Replace(template, "{{.Question}}", pCtx.rewrittenQuery, 1)

	pCtx.finalContext = template
}

func (s *ChatService) streamGenerate(ctx context.Context, pCtx *chatPipelineContext) error {
	llmClient := s.getLLMClient(pCtx.request.Provider)
	if llmClient == nil {
		return fmt.Errorf("no LLM client available. Please configure OPENAI_API_KEY or ANTHROPIC_API_KEY")
	}

	messages := []llm.Message{
		{Role: "system", Content: s.config.Prompts.System},
	}

	// Add history
	messages = append(messages, pCtx.history...)

	// Add context + question
	if pCtx.finalContext != "" {
		messages = append(messages, llm.Message{
			Role:    "user",
			Content: pCtx.finalContext,
		})
	} else {
		messages = append(messages, llm.Message{
			Role:    "user",
			Content: pCtx.request.Query,
		})
	}

	opts := llm.Options{
		Model:       pCtx.request.Model,
		Temperature: 0.7,
		MaxTokens:   4096,
	}

	stream, err := llmClient.ChatStream(ctx, messages, opts)
	if err != nil {
		return err
	}

	for chunk := range stream {
		if chunk.Error != nil {
			pCtx.eventBus.Emit(ctx, event.Event{
				Type: event.EventChatError,
				Data: event.ErrorData{Message: chunk.Error.Error()},
			})
			return chunk.Error
		}

		if chunk.Content != "" {
			pCtx.response.WriteString(chunk.Content)
			pCtx.eventBus.Emit(ctx, event.Event{
				Type: event.EventChatStream,
				Data: event.StreamData{Content: chunk.Content, Done: false},
			})
		}

		if chunk.Done {
			pCtx.eventBus.Emit(ctx, event.Event{
				Type: event.EventChatComplete,
				Data: event.StreamData{Content: "", Done: true},
			})
		}
	}

	return nil
}

func (s *ChatService) saveMessages(ctx context.Context, pCtx *chatPipelineContext) error {
	// Save user message
	userMsg := &models.Message{
		ID:         uuid.New().String(),
		SessionID:  pCtx.request.SessionID,
		Role:       models.RoleUser,
		Content:    pCtx.request.Query,
		References: "[]",
	}
	if err := s.messageRepo.Create(ctx, userMsg); err != nil {
		return err
	}

	// Auto-title session on first message
	if len(pCtx.history) == 0 {
		title := pCtx.request.Query
		if len(title) > 60 {
			title = title[:57] + "..."
		}
		if session, err := s.sessionRepo.GetByID(ctx, pCtx.request.SessionID); err == nil {
			session.Title = title
			if err := s.sessionRepo.Update(ctx, session); err != nil {
				log.Printf("Failed to auto-title session: %v", err)
			}
		}
	}

	// Build references JSON for assistant message
	refsJSON := "[]"
	if len(pCtx.rerankResults) > 0 {
		refs := make([]map[string]interface{}, 0, len(pCtx.rerankResults))
		for _, r := range pCtx.rerankResults {
			refs = append(refs, map[string]interface{}{
				"document_id": r.DocumentID,
				"chunk_id":    r.ChunkID,
				"score":       r.Score,
				"content":     truncate(r.Content, 200),
			})
		}
		if data, err := json.Marshal(refs); err == nil {
			refsJSON = string(data)
		}
	}

	// Save assistant message
	assistantMsg := &models.Message{
		ID:         uuid.New().String(),
		SessionID:  pCtx.request.SessionID,
		Role:       models.RoleAssistant,
		Content:    pCtx.response.String(),
		References: refsJSON,
	}
	return s.messageRepo.Create(ctx, assistantMsg)
}

func (s *ChatService) getLLMClient(provider string) llm.Client {
	return llm.Resolve(s.llmClients, provider)
}

// CreateSession creates a new chat session
func (s *ChatService) CreateSession(ctx context.Context, userID, title, kbID string) (*models.Session, error) {
	session := &models.Session{
		ID:              uuid.New().String(),
		UserID:          userID,
		Title:           title,
		KnowledgeBaseID: kbID,
	}
	if err := s.sessionRepo.Create(ctx, session); err != nil {
		return nil, err
	}
	return session, nil
}

func (s *ChatService) ListSessions(ctx context.Context, userID string) ([]*models.Session, error) {
	return s.sessionRepo.ListByUserID(ctx, userID)
}

func (s *ChatService) GetMessages(ctx context.Context, sessionID string, limit int) ([]*models.Message, error) {
	if limit <= 0 {
		limit = 100
	}
	return s.messageRepo.GetRecentBySession(ctx, sessionID, limit)
}

func (s *ChatService) UpdateSession(ctx context.Context, sessionID, title string) (*models.Session, error) {
	session, err := s.sessionRepo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	session.Title = title
	if err := s.sessionRepo.Update(ctx, session); err != nil {
		return nil, err
	}
	return session, nil
}

func (s *ChatService) DeleteSession(ctx context.Context, sessionID string) error {
	if err := s.messageRepo.DeleteBySessionID(ctx, sessionID); err != nil {
		return err
	}
	return s.sessionRepo.Delete(ctx, sessionID)
}
