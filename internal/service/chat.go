package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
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
	searchSvc         *SearchService
	rerankSvc         *RerankService
	llmClients        map[llm.Provider]llm.Client
	messageRepo       repository.MessageRepository
	sessionRepo       repository.SessionRepository
	chunkRepo         repository.ChunkRepository
	docRepo           repository.DocumentRepository
	kbRepo            repository.KnowledgeBaseRepository
	resumeProfileRepo repository.ResumeProfileRepository
	config            *config.Config
}

func NewChatService(
	searchSvc *SearchService,
	rerankSvc *RerankService,
	llmClients map[llm.Provider]llm.Client,
	messageRepo repository.MessageRepository,
	sessionRepo repository.SessionRepository,
	chunkRepo repository.ChunkRepository,
	docRepo repository.DocumentRepository,
	kbRepo repository.KnowledgeBaseRepository,
	resumeProfileRepo repository.ResumeProfileRepository,
	cfg *config.Config,
) *ChatService {
	return &ChatService{
		searchSvc:         searchSvc,
		rerankSvc:         rerankSvc,
		llmClients:        llmClients,
		messageRepo:       messageRepo,
		sessionRepo:       sessionRepo,
		chunkRepo:         chunkRepo,
		docRepo:           docRepo,
		kbRepo:            kbRepo,
		resumeProfileRepo: resumeProfileRepo,
		config:            cfg,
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
	kbType         string // "general", "resume", etc.
	history        []llm.Message
	rawMessages    []*models.Message // Raw messages for history reference extraction
	rewrittenQuery string
	searchResults  []*vectorstore.SearchResult
	rerankResults  []*vectorstore.SearchResult
	finalContext   string
	references     []event.ReferenceItem
	docTitles      map[string]string
	response       strings.Builder
	eventBus       *event.EventBus
}

// AuthorizeChat checks, before anything streams, that the session and every
// requested knowledge base belong to userID. It returns the deduplicated KB
// ids, or ErrSessionNotFound / ErrKBNotFound.
func (s *ChatService) AuthorizeChat(ctx context.Context, userID, sessionID string, kbIDs []string) ([]string, error) {
	if _, err := s.ownedSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	return RequireOwnedKBs(ctx, s.kbRepo, userID, kbIDs)
}

// StreamChat runs the chat pipeline. Callers must pass AuthorizeChat first.
func (s *ChatService) StreamChat(ctx context.Context, req *ChatRequest, userID string, eventBus *event.EventBus) error {
	req.Provider, req.Model = applyPreferences(ctx, s.llmClients, req.Provider, req.Model)

	pCtx := &chatPipelineContext{
		request:  req,
		userID:   userID,
		kbType:   "general",
		eventBus: eventBus,
	}

	// Resolve KB type
	if len(req.KnowledgeBaseIDs) > 0 && s.kbRepo != nil {
		if kb, err := s.kbRepo.GetByID(ctx, req.KnowledgeBaseIDs[0]); err == nil && kb.Type != "" {
			pCtx.kbType = kb.Type
			log.Printf("Chat using KB type: %s", pCtx.kbType)
		}
	}

	// Stage 1: Load conversation history
	if err := s.loadHistory(ctx, pCtx); err != nil {
		return fmt.Errorf("load history: %w", err)
	}

	// Stage 2: Rewrite query for context resolution
	if len(pCtx.history) > 0 && s.config.Conversation.EnableRewrite {
		emitThinking(ctx, eventBus, "Understanding your question")
	}
	if err := s.rewriteQuery(ctx, pCtx); err != nil {
		log.Printf("Query rewrite failed (using original): %v", err)
		pCtx.rewrittenQuery = req.Query
	}

	// Stage 3: Hybrid search (vector + keyword + graph)
	if len(req.KnowledgeBaseIDs) > 0 {
		emitThinking(ctx, eventBus, "Searching your knowledge base")
		if err := s.search(ctx, pCtx); err != nil {
			log.Printf("Search failed: %v", err)
		}
	}

	// Stage 3.5: Add history references for continuity
	s.addHistoryReferences(pCtx)

	// Stage 4: Rerank results
	if len(pCtx.searchResults) > 0 && s.config.Conversation.EnableRerank {
		emitThinking(ctx, eventBus, fmt.Sprintf("Ranking %d passages", len(pCtx.searchResults)))
		if err := s.rerank(ctx, pCtx); err != nil {
			log.Printf("Rerank failed (using original order): %v", err)
			pCtx.rerankResults = pCtx.searchResults
		}
	} else {
		pCtx.rerankResults = pCtx.searchResults
	}

	// Stage 4.5: Merge & Expand short chunks with neighbors
	s.mergeAndExpandChunks(ctx, pCtx)

	// Stage 5: Filter top-K
	s.filterTopK(pCtx)

	// Emit references (with document titles so the UI can label sources)
	s.buildReferences(ctx, pCtx)
	if len(pCtx.references) > 0 {
		eventBus.Emit(ctx, event.Event{
			Type: event.EventReferences,
			Data: event.ReferenceData{References: pCtx.references},
		})
	}

	// Stage 6: Format context
	s.formatContext(pCtx)
	emitThinking(ctx, eventBus, "Writing the answer")

	// Stage 7: Stream LLM response
	if err := s.streamGenerate(ctx, pCtx); err != nil {
		if IsReadinessError(err) {
			return err // short Settings hint, shown as is
		}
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

	// Store raw messages for history reference extraction
	pCtx.rawMessages = messages

	pCtx.history = make([]llm.Message, 0, len(messages))
	for _, msg := range messages {
		pCtx.history = append(pCtx.history, llm.Message{
			Role:    string(msg.Role),
			Content: StripFollowups(msg.Content),
		})
	}

	return nil
}

// addHistoryReferences pulls knowledge references from previous conversation turns
// and includes them in search results for continuity across multi-turn conversations.
func (s *ChatService) addHistoryReferences(pCtx *chatPipelineContext) {
	if len(pCtx.rawMessages) == 0 {
		return
	}

	// Walk messages in reverse to find the most recent assistant message with references
	for i := len(pCtx.rawMessages) - 1; i >= 0; i-- {
		msg := pCtx.rawMessages[i]
		if msg.Role != models.RoleAssistant || msg.References == "" || msg.References == "[]" {
			continue
		}

		// Parse references JSON
		var refs []struct {
			DocumentID string  `json:"document_id"`
			ChunkID    string  `json:"chunk_id"`
			Score      float64 `json:"score"`
			Content    string  `json:"content"`
		}
		if err := json.Unmarshal([]byte(msg.References), &refs); err != nil {
			log.Printf("Failed to parse history references: %v", err)
			break
		}

		historyCount := 0
		for _, ref := range refs {
			if ref.Content == "" || ref.ChunkID == "" {
				continue
			}
			pCtx.searchResults = append(pCtx.searchResults, &vectorstore.SearchResult{
				ID:            ref.ChunkID,
				Content:       ref.Content,
				Score:         0.5, // Lower score so they don't dominate
				OriginalScore: 0.5,
				DocumentID:    ref.DocumentID,
				ChunkID:       ref.ChunkID,
				MatchType:     "history",
			})
			historyCount++
		}

		if historyCount > 0 {
			log.Printf("Added %d history references from previous turn", historyCount)
		}
		break // Only use the most recent assistant message
	}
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

	llmClient := s.getLLMClient(ctx, pCtx.request.Provider)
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

// mergeAndExpandChunks expands short chunks with neighboring content
// and merges adjacent chunks from the same document.
func (s *ChatService) mergeAndExpandChunks(ctx context.Context, pCtx *chatPipelineContext) {
	if len(pCtx.rerankResults) == 0 || s.chunkRepo == nil {
		return
	}

	const (
		minLen = 350 // Minimum content length in chars
		maxLen = 850 // Maximum merged content length
	)

	// Step 1: Expand short chunks by walking prev/next chunk links.
	for _, result := range pCtx.rerankResults {
		if len(result.Content) >= minLen || result.DocumentID == "" || result.ChunkID == "" {
			continue
		}

		base, err := s.chunkRepo.GetByID(ctx, result.ChunkID)
		if err != nil {
			continue
		}

		var prevIDs []string
		cursor := base.PrevChunkID
		for i := 0; i < 2 && cursor != ""; i++ {
			prevIDs = append(prevIDs, cursor)
			prev, err := s.chunkRepo.GetByID(ctx, cursor)
			if err != nil {
				break
			}
			cursor = prev.PrevChunkID
		}

		var ids []string
		for i := len(prevIDs) - 1; i >= 0; i-- {
			ids = append(ids, prevIDs[i])
		}
		ids = append(ids, base.ID)

		cursor = base.NextChunkID
		for i := 0; i < 2 && cursor != ""; i++ {
			ids = append(ids, cursor)
			next, err := s.chunkRepo.GetByID(ctx, cursor)
			if err != nil {
				break
			}
			cursor = next.NextChunkID
		}

		if len(ids) <= 1 {
			continue
		}
		chunks, err := s.chunkRepo.ListByIDs(ctx, ids)
		if err != nil {
			continue
		}
		byID := make(map[string]*models.Chunk, len(chunks))
		for _, c := range chunks {
			byID[c.ID] = c
		}

		var merged string
		for _, id := range ids {
			c, ok := byID[id]
			if !ok || c.Content == "" {
				continue
			}
			merged = concatNoOverlap(merged, c.Content)
			if len(merged) > maxLen {
				merged = merged[:maxLen]
				break
			}
		}

		if merged != "" && len(merged) > len(result.Content) {
			log.Printf("Expanded chunk %s: %d -> %d chars", result.ChunkID, len(result.Content), len(merged))
			result.Content = merged
		}
	}

	// Step 2: Merge adjacent chunks from the same document
	// Group by document ID
	type docChunk struct {
		result *vectorstore.SearchResult
		idx    int // original index
	}
	docGroups := make(map[string][]docChunk)
	for i, r := range pCtx.rerankResults {
		if r.DocumentID != "" {
			docGroups[r.DocumentID] = append(docGroups[r.DocumentID], docChunk{result: r, idx: i})
		}
	}

	removeSet := make(map[int]bool)
	for _, chunks := range docGroups {
		if len(chunks) < 2 {
			continue
		}
		// Sort by ChunkIndex
		sort.Slice(chunks, func(i, j int) bool {
			return chunks[i].result.ChunkIndex < chunks[j].result.ChunkIndex
		})

		// Merge consecutive chunks (ChunkIndex difference of 1)
		for i := 0; i < len(chunks)-1; i++ {
			curr := chunks[i]
			next := chunks[i+1]
			if next.result.ChunkIndex-curr.result.ChunkIndex == 1 {
				// Merge next into curr
				merged := curr.result.Content + "\n" + next.result.Content
				if len(merged) <= maxLen {
					curr.result.Content = merged
					if next.result.Score > curr.result.Score {
						curr.result.Score = next.result.Score
					}
					removeSet[next.idx] = true
					log.Printf("Merged adjacent chunks %d and %d from doc %s",
						curr.result.ChunkIndex, next.result.ChunkIndex, curr.result.DocumentID)
				}
			}
		}
	}

	// Remove merged duplicates
	if len(removeSet) > 0 {
		var filtered []*vectorstore.SearchResult
		for i, r := range pCtx.rerankResults {
			if !removeSet[i] {
				filtered = append(filtered, r)
			}
		}
		pCtx.rerankResults = filtered
	}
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
		if title := pCtx.docTitles[r.DocumentID]; title != "" {
			contextBuilder.WriteString(fmt.Sprintf("--- Source [%d] · %s (score: %.2f) ---\n", i+1, title, r.Score))
		} else {
			contextBuilder.WriteString(fmt.Sprintf("--- Source [%d] (score: %.2f) ---\n", i+1, r.Score))
		}
		contextBuilder.WriteString(r.Content)
		contextBuilder.WriteString("\n\n")
	}

	// Use resume-specific template when applicable
	if pCtx.kbType == "resume" && s.config.Prompts.ResumeContextTemplate != "" {
		template := s.config.Prompts.ResumeContextTemplate
		// Build profile summary from search results' document IDs
		profileSummary := s.buildResumeProfileSummary(pCtx)
		template = strings.Replace(template, "{{.Profile}}", profileSummary, 1)
		template = strings.Replace(template, "{{.Context}}", contextBuilder.String(), 1)
		template = strings.Replace(template, "{{.Question}}", pCtx.rewrittenQuery, 1)
		pCtx.finalContext = template
		return
	}

	template := s.config.Prompts.ContextTemplate
	template = strings.Replace(template, "{{.Context}}", contextBuilder.String(), 1)
	template = strings.Replace(template, "{{.Question}}", pCtx.rewrittenQuery, 1)

	pCtx.finalContext = template
}

// buildResumeProfileSummary creates a summary of candidate profiles referenced in search results
func (s *ChatService) buildResumeProfileSummary(pCtx *chatPipelineContext) string {
	if s.resumeProfileRepo == nil || len(pCtx.rerankResults) == 0 {
		return "No candidate profiles found."
	}

	// Collect unique document IDs from results
	seenDocs := make(map[string]bool)
	for _, r := range pCtx.rerankResults {
		if r.DocumentID != "" {
			seenDocs[r.DocumentID] = true
		}
	}

	var summary strings.Builder
	for docID := range seenDocs {
		profile, err := s.resumeProfileRepo.GetByDocumentID(context.Background(), docID)
		if err != nil || profile == nil {
			continue
		}
		summary.WriteString(fmt.Sprintf("**%s**", profile.CandidateName))
		if profile.Email != "" {
			summary.WriteString(fmt.Sprintf(" | %s", profile.Email))
		}
		summary.WriteString("\n")
		if profile.Summary != "" {
			summary.WriteString(fmt.Sprintf("Summary: %s\n", profile.Summary))
		}
		summary.WriteString(fmt.Sprintf("Skills: %s\n", profile.Skills))
		summary.WriteString("\n")
	}

	if summary.Len() == 0 {
		return "No candidate profiles found."
	}
	return summary.String()
}

func (s *ChatService) streamGenerate(ctx context.Context, pCtx *chatPipelineContext) error {
	llmClient := s.getLLMClient(ctx, pCtx.request.Provider)
	if llmClient == nil {
		return ErrNeedModelKey
	}

	// Select system prompt based on KB type
	systemPrompt := s.config.Prompts.System
	if pCtx.kbType == "resume" && s.config.Prompts.ResumeSystem != "" {
		systemPrompt = s.config.Prompts.ResumeSystem
	}

	messages := []llm.Message{
		{Role: "system", Content: systemPrompt},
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

	// Touch the session so the most recently active chat sorts first, and
	// auto-title it on the first message.
	if session, err := s.sessionRepo.GetByID(ctx, pCtx.request.SessionID); err == nil {
		if len(pCtx.history) == 0 {
			title := []rune(pCtx.request.Query)
			if len(title) > 60 {
				title = append(title[:57], []rune("...")...)
			}
			session.Title = string(title)
		}
		if err := s.sessionRepo.Update(ctx, session); err != nil {
			log.Printf("Failed to update session: %v", err)
		}
	}

	// Build references JSON for assistant message
	refsJSON := "[]"
	if len(pCtx.references) > 0 {
		if data, err := json.Marshal(pCtx.references); err == nil {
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

// buildReferences converts the final ranked results into reference items and
// resolves each document's title once per request.
func (s *ChatService) buildReferences(ctx context.Context, pCtx *chatPipelineContext) {
	pCtx.docTitles = make(map[string]string)
	if len(pCtx.rerankResults) == 0 {
		return
	}
	refs := make([]event.ReferenceItem, 0, len(pCtx.rerankResults))
	for _, r := range pCtx.rerankResults {
		title, seen := pCtx.docTitles[r.DocumentID]
		if !seen && r.DocumentID != "" && s.docRepo != nil {
			if doc, err := s.docRepo.GetByID(ctx, r.DocumentID); err == nil {
				title = firstNonEmpty(doc.Title, doc.FileName)
			}
			pCtx.docTitles[r.DocumentID] = title
		}
		refs = append(refs, event.ReferenceItem{
			Content:         truncate(r.Content, 400),
			DocumentID:      r.DocumentID,
			DocumentTitle:   title,
			KnowledgeBaseID: r.KnowledgeBaseID,
			ChunkID:         r.ChunkID,
			ChunkIndex:      r.ChunkIndex,
			MatchType:       r.MatchType,
			Score:           r.Score,
		})
	}
	pCtx.references = refs
}

func (s *ChatService) getLLMClient(ctx context.Context, provider string) llm.Client {
	return llm.ResolveContext(ctx, s.llmClients, provider)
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

// ownedSession returns ErrSessionNotFound unless the session exists and belongs to userID.
func (s *ChatService) ownedSession(ctx context.Context, userID, sessionID string) (*models.Session, error) {
	session, err := s.sessionRepo.GetByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}
	if session.UserID != userID {
		return nil, ErrSessionNotFound
	}
	return session, nil
}

func (s *ChatService) GetMessages(ctx context.Context, userID, sessionID string, limit int) ([]*models.Message, error) {
	if _, err := s.ownedSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	return s.messageRepo.GetRecentBySession(ctx, sessionID, limit)
}

func (s *ChatService) UpdateSession(ctx context.Context, userID, sessionID, title string) (*models.Session, error) {
	session, err := s.ownedSession(ctx, userID, sessionID)
	if err != nil {
		return nil, err
	}
	session.Title = title
	if err := s.sessionRepo.Update(ctx, session); err != nil {
		return nil, err
	}
	return session, nil
}

// concatNoOverlap joins two strings, removing an overlapping suffix/prefix so
// expanded neighbor chunks read as continuous text.
func concatNoOverlap(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	minLen := len(a)
	if len(b) < minLen {
		minLen = len(b)
	}
	for k := minLen; k > 0; k-- {
		if a[len(a)-k:] == b[:k] {
			return a + b[k:]
		}
	}
	return a + "\n" + b
}

func (s *ChatService) DeleteSession(ctx context.Context, userID, sessionID string) error {
	if _, err := s.ownedSession(ctx, userID, sessionID); err != nil {
		return err
	}
	if err := s.messageRepo.DeleteBySessionID(ctx, sessionID); err != nil {
		return err
	}
	return s.sessionRepo.Delete(ctx, sessionID)
}
