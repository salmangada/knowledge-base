package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/salman/knowledge-base/internal/trace"
	"sort"
	"strings"
	"time"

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
	summaries         repository.SummaryRepository // optional (SetSummaries)
	config            *config.Config
}

// SetSummaries lets summaries and comparisons use the section summaries
// written at ingest; without it they use excerpts.
func (s *ChatService) SetSummaries(repo repository.SummaryRepository) { s.summaries = repo }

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
	// DocumentIDs are documents the user selected for this question. They
	// limit every search and are what "this document" means.
	DocumentIDs []string `json:"document_ids,omitempty"`
	Model       string   `json:"model,omitempty"`
	Provider    string   `json:"provider,omitempty"`
}

type chatPipelineContext struct {
	request        *ChatRequest
	userID         string
	kbType         string // "general", "resume", etc.
	history        []llm.Message
	rawMessages    []*models.Message // Raw messages for history reference extraction
	rewrittenQuery string
	plan           *QueryPlan
	catalog        []catalogDoc // documents the planner chose from
	taskNote       string       // what the context is, for summaries and comparisons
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

// AuthorizeDocuments checks the documents a user selected for a chat: each
// must exist, belong to userID and, when knowledge bases are given, be in one
// of them. With no knowledge bases, the documents' own are used. It returns
// the document IDs (deduplicated, in order) and the knowledge bases to
// search, or ErrDocNotFound.
func (s *ChatService) AuthorizeDocuments(ctx context.Context, userID string, docIDs, kbIDs []string) ([]string, []string, error) {
	docIDs = uniqueIDs(docIDs)
	if len(docIDs) == 0 {
		return nil, kbIDs, nil
	}
	if s.docRepo == nil {
		return nil, nil, ErrDocNotFound
	}
	allowed := map[string]bool{}
	for _, id := range kbIDs {
		allowed[id] = true
	}
	var docKBs []string
	for _, id := range docIDs {
		doc, err := s.docRepo.GetByID(ctx, id)
		if err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				return nil, nil, ErrDocNotFound
			}
			return nil, nil, err
		}
		if doc.UserID != userID || (len(kbIDs) > 0 && !allowed[doc.KnowledgeBaseID]) {
			return nil, nil, ErrDocNotFound
		}
		docKBs = append(docKBs, doc.KnowledgeBaseID)
	}
	if len(kbIDs) == 0 {
		kbIDs = uniqueIDs(docKBs)
	}
	return docIDs, kbIDs, nil
}

// StreamChat runs the chat pipeline. Callers must pass AuthorizeChat (and,
// with selected documents, AuthorizeDocuments) first.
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
			trace.Logf(ctx, "Chat using KB type: %s", pCtx.kbType)
		}
	}

	// Stage 1: Load conversation history
	if err := s.loadHistory(ctx, pCtx); err != nil {
		return fmt.Errorf("load history: %w", err)
	}

	// Stage 2: Plan the answer: a lookup, a summary, a comparison or a
	// clarifying question, and over which documents. For follow-ups this also
	// makes the question self-contained (it replaces the rewrite call).
	if len(pCtx.history) > 0 && (s.config.Conversation.EnableRewrite || s.config.Conversation.EnablePlanner) {
		emitThinking(ctx, eventBus, "Understanding your question")
	}
	pCtx.plan = s.planQuestion(ctx, pCtx)
	pCtx.rewrittenQuery = pCtx.plan.Query

	switch pCtx.plan.Op {
	case PlanClarify:
		return s.replyDirectly(ctx, pCtx, pCtx.plan.Clarify, pCtx.plan.Followups)

	case PlanSummarize, PlanCompare:
		emitThinking(ctx, eventBus, planThinking(pCtx.plan, pCtx.catalog))
		s.gatherDocuments(ctx, pCtx, pCtx.plan)
		if len(pCtx.rerankResults) == 0 {
			// None of the documents could be read: search instead of
			// answering without context.
			trace.Logf(ctx, "No document context gathered; falling back to lookup")
			pCtx.taskNote = ""
			s.runLookup(ctx, pCtx)
		}

	default:
		s.runLookup(ctx, pCtx)
	}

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
		trace.Logf(ctx, "Failed to save messages: %v", err)
	}

	return nil
}

// runLookup is the search path: hybrid search over the plan's scope, earlier
// answers' sources, rerank, neighbour expansion, top-K and whole small
// documents.
func (s *ChatService) runLookup(ctx context.Context, pCtx *chatPipelineContext) {
	eventBus := pCtx.eventBus

	// Stage 3: Hybrid search (vector + keyword + graph)
	if len(pCtx.request.KnowledgeBaseIDs) > 0 {
		emitThinking(ctx, eventBus, "Searching your knowledge base")
		if err := s.search(ctx, pCtx); err != nil {
			trace.Logf(ctx, "Search failed: %v", err)
		}
	}

	// Stage 3.5: Add history references for continuity
	s.addHistoryReferences(ctx, pCtx)

	// Stage 4: Rerank results
	if len(pCtx.searchResults) > 0 && s.config.Conversation.EnableRerank {
		emitThinking(ctx, eventBus, fmt.Sprintf("Ranking %d passages", len(pCtx.searchResults)))
		if err := s.rerank(ctx, pCtx); err != nil {
			trace.Logf(ctx, "Rerank failed (using original order): %v", err)
			pCtx.rerankResults = pCtx.searchResults
		}
	} else {
		pCtx.rerankResults = pCtx.searchResults
	}

	// Stage 4.5: Merge & Expand short chunks with neighbors
	s.mergeAndExpandChunks(ctx, pCtx)

	// Stage 5: Filter top-K
	s.filterTopK(pCtx)

	// Stage 5.5: Send short documents whole instead of as fragments
	s.expandSmallDocuments(ctx, pCtx)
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
		trace.Logf(ctx, "Query rewritten: %q -> %q", pCtx.request.Query, rewritten)
	} else {
		pCtx.rewrittenQuery = pCtx.request.Query
	}

	return nil
}

func (s *ChatService) search(ctx context.Context, pCtx *chatPipelineContext) error {
	query := pCtx.rewrittenQuery
	topK := s.config.Conversation.EmbeddingTopK

	var scope []string
	if pCtx.plan != nil {
		scope = pCtx.plan.DocumentIDs
	}
	results, err := s.searchSvc.HybridSearchInDocs(ctx, query, pCtx.request.KnowledgeBaseIDs, scope, topK)
	if err != nil {
		return err
	}

	pCtx.searchResults = results
	trace.Logf(ctx, "Search returned %d results for query: %q", len(results), query)
	return nil
}

func (s *ChatService) rerank(ctx context.Context, pCtx *chatPipelineContext) error {
	query := pCtx.rewrittenQuery
	reranked, err := s.rerankSvc.Rerank(ctx, query, pCtx.searchResults)
	if err != nil {
		return err
	}
	pCtx.rerankResults = reranked
	trace.Logf(ctx, "Rerank: %d -> %d results", len(pCtx.searchResults), len(reranked))
	return nil
}

// mergeAndExpandChunks expands short chunks with neighboring content
// and merges adjacent chunks from the same document.
func (s *ChatService) mergeAndExpandChunks(ctx context.Context, pCtx *chatPipelineContext) {
	if len(pCtx.rerankResults) == 0 || s.chunkRepo == nil {
		return
	}

	const (
		minLen         = 350 // Minimum content length in chars
		maxLen         = 850 // Maximum merged content length
		neighborRadius = 2   // chunks read on each side of a short chunk
	)

	// Step 1: Expand short chunks with the chunks around them. One query loads
	// the window of every short hit; walking prev/next links instead cost a
	// round trip per neighbour, one after another.
	var short []*vectorstore.SearchResult
	var shortIDs []string
	for _, result := range pCtx.rerankResults {
		if len(result.Content) >= minLen || result.DocumentID == "" || result.ChunkID == "" {
			continue
		}
		short = append(short, result)
		shortIDs = append(shortIDs, result.ChunkID)
	}
	if len(short) > 0 {
		window, err := s.chunkRepo.ListWindows(ctx, shortIDs, neighborRadius)
		if err != nil {
			trace.Logf(ctx, "Loading neighbours of %d short chunks failed: %v", len(short), err)
		}
		byID := make(map[string]*models.Chunk, len(window))
		byDoc := make(map[string][]*models.Chunk)
		for _, c := range window {
			byID[c.ID] = c
			byDoc[c.DocumentID] = append(byDoc[c.DocumentID], c) // in chunk_index order
		}

		for _, result := range short {
			base, ok := byID[result.ChunkID]
			if !ok {
				continue
			}
			var merged string
			for _, c := range byDoc[base.DocumentID] {
				if c.ChunkIndex < base.ChunkIndex-neighborRadius || c.ChunkIndex > base.ChunkIndex+neighborRadius || c.Content == "" {
					continue
				}
				merged = concatNoOverlap(merged, c.Content)
				if len(merged) > maxLen {
					merged = merged[:maxLen]
					break
				}
			}

			if merged != "" && len(merged) > len(result.Content) {
				trace.Logf(ctx, "Expanded chunk %s: %d -> %d chars", result.ChunkID, len(result.Content), len(merged))
				result.Content = merged
			}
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
					trace.Logf(ctx, "Merged adjacent chunks %d and %d from doc %s",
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
	pCtx.rerankResults = withinBudget(pCtx.rerankResults, s.config.Conversation.ContextBudgetChars)
}

// withinBudget keeps the best results, in order, while their text fits in
// budget characters. The first result is always kept; budget <= 0 keeps all.
func withinBudget(results []*vectorstore.SearchResult, budget int) []*vectorstore.SearchResult {
	if budget <= 0 {
		return results
	}
	used := 0
	for i, r := range results {
		used += len(r.Content)
		if i > 0 && used > budget {
			return results[:i]
		}
	}
	return results
}

// defaultAnswerTemperature applies when answer_temperature is not set.
const defaultAnswerTemperature = 0.2

// answerTemperature is the configured temperature of the chat answer.
func (s *ChatService) answerTemperature() float64 {
	if t := s.config.Conversation.AnswerTemperature; t > 0 {
		return t
	}
	return defaultAnswerTemperature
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
		profileSummary := s.buildResumeProfileSummary(context.Background(), pCtx)
		template = strings.Replace(template, "{{.Profile}}", profileSummary, 1)
		template = strings.Replace(template, "{{.Context}}", contextBuilder.String(), 1)
		template = strings.Replace(template, "{{.Question}}", pCtx.rewrittenQuery, 1)
		pCtx.finalContext = withTaskNote(pCtx.taskNote, template)
		return
	}

	template := s.config.Prompts.ContextTemplate
	template = strings.Replace(template, "{{.Context}}", contextBuilder.String(), 1)
	template = strings.Replace(template, "{{.Question}}", pCtx.rewrittenQuery, 1)

	pCtx.finalContext = withTaskNote(pCtx.taskNote, template)
}

// withTaskNote puts a summary's or comparison's task note before the context.
func withTaskNote(note, prompt string) string {
	if note == "" {
		return prompt
	}
	return note + "\n\n" + prompt
}

// buildResumeProfileSummary renders the saved profile of every resume among
// the final results, in result order.
func (s *ChatService) buildResumeProfileSummary(ctx context.Context, pCtx *chatPipelineContext) string {
	if s.resumeProfileRepo == nil || len(pCtx.rerankResults) == 0 {
		return "No candidate profiles found."
	}

	now := time.Now()
	seenDocs := make(map[string]bool)
	var summary strings.Builder
	var cands []namedRoles
	for _, r := range pCtx.rerankResults {
		if r.DocumentID == "" || seenDocs[r.DocumentID] {
			continue
		}
		seenDocs[r.DocumentID] = true
		profile, err := s.resumeProfileRepo.GetByDocumentID(ctx, r.DocumentID)
		if err != nil || profile == nil {
			continue
		}
		summary.WriteString(formatResumeProfile(profile, now))
		summary.WriteString("\n")
		cands = append(cands, namedRoles{name: firstNonEmpty(strings.TrimSpace(profile.CandidateName), "Candidate"), roles: profileRoles(profile, now)})
	}
	summary.WriteString(sharedEmploymentBlock(cands))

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
	systemPrompt = withTodayDate(systemPrompt, time.Now())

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
		Temperature: s.answerTemperature(),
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
			trace.Logf(ctx, "Failed to update session: %v", err)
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
