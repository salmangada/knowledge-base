package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/salman/knowledge-base/internal/trace"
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
	// Replace is the chat's last question when this one is asked in its place.
	Replace string `json:"replace,omitempty"`
}

type chatPipelineContext struct {
	request        *ChatRequest
	userID         string
	kbType         string // "general", "resume", etc.
	history        []llm.Message
	rawMessages    []*models.Message // Raw messages for history reference extraction
	replaced       *models.Message   // the question asked again (request.Replace)
	questionID     string            // "" when the question could not be saved
	answerID       string
	rewrittenQuery string
	plan           *QueryPlan
	catalog        []catalogDoc // documents the planner chose from
	taskNote       string       // what the context is, for summaries and comparisons
	searchResults  []*vectorstore.SearchResult
	bestOfParts    []*vectorstore.SearchResult // each part's best hits, when the question has parts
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

	// The question is saved first and the answer however it ends, so a stop,
	// a closed tab or an error loses neither.
	if err := s.saveQuestion(ctx, pCtx); err != nil {
		return err
	}
	pCtx.answerID = uuid.New().String()
	if pCtx.questionID != "" {
		eventBus.Emit(ctx, event.Event{
			Type: event.EventTurn,
			Data: event.TurnData{QuestionID: pCtx.questionID, AnswerID: pCtx.answerID},
		})
	}
	err := s.answer(ctx, pCtx)
	s.saveAnswer(ctx, pCtx, answerStatus(ctx, err))
	return err
}

// answer plans, gathers context for and streams the answer to one question.
func (s *ChatService) answer(ctx context.Context, pCtx *chatPipelineContext) error {
	eventBus := pCtx.eventBus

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
			if err := s.runLookup(ctx, pCtx); err != nil {
				return err
			}
		}

	default:
		if err := s.runLookup(ctx, pCtx); err != nil {
			return err
		}
	}

	if len(pCtx.rerankResults) == 0 && len(pCtx.request.KnowledgeBaseIDs) > 0 && !isSmallTalk(pCtx.request.Query) {
		return s.replyNothingFound(ctx, pCtx)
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
	return s.streamGenerate(ctx, pCtx)
}

// runLookup is the search path: hybrid search over the plan's scope, earlier
// answers' sources, rerank, neighbour expansion, top-K and whole small
// documents. It fails when the knowledge bases could not be searched.
func (s *ChatService) runLookup(ctx context.Context, pCtx *chatPipelineContext) error {
	eventBus := pCtx.eventBus

	// Stage 3: Hybrid search (vector + keyword + graph)
	if len(pCtx.request.KnowledgeBaseIDs) > 0 {
		label := "Searching your knowledge base"
		if pCtx.plan != nil && len(pCtx.plan.Searches) > 0 {
			label = "Searching for each part of your question"
		}
		emitThinking(ctx, eventBus, label)
		if err := s.search(ctx, pCtx); err != nil {
			return searchError(ctx, err)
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
	pCtx.rerankResults = keepFirst(pCtx.rerankResults, pCtx.bestOfParts)

	s.assembleContext(ctx, pCtx)
	return nil
}

// assembleContext turns the ranked hits into the passages the answer model
// gets: neighbours added, cut to top-K and the budget, and short documents
// sent whole.
func (s *ChatService) assembleContext(ctx context.Context, pCtx *chatPipelineContext) {
	s.buildPassages(ctx, pCtx)
	s.filterTopK(pCtx)
	s.expandSmallDocuments(ctx, pCtx)
}

func (s *ChatService) loadHistory(ctx context.Context, pCtx *chatPipelineContext) error {
	maxRounds := s.config.Conversation.MaxRounds
	if maxRounds <= 0 {
		maxRounds = 5
	}

	limit := maxRounds * 2
	replace := pCtx.request.Replace
	if replace != "" {
		limit += 2 // the turn being replaced
	}
	messages, err := s.messageRepo.GetRecentBySession(ctx, pCtx.request.SessionID, limit)
	if err != nil {
		return err
	}
	for i, m := range messages {
		if replace != "" && m.ID == replace && m.Role == models.RoleUser {
			pCtx.replaced, messages = m, messages[:i]
			break
		}
	}

	// Store raw messages for history reference extraction
	pCtx.rawMessages = messages

	pCtx.history = modelHistory(messages, s.config.Conversation.HistoryBudgetChars)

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
	if pCtx.plan != nil && len(pCtx.plan.Searches) > 0 {
		var err error
		pCtx.searchResults, pCtx.bestOfParts, err = s.searchParts(ctx, pCtx.plan.Searches, pCtx.request.KnowledgeBaseIDs, scope, topK)
		trace.Logf(ctx, "Search returned %d results for the parts %q", len(pCtx.searchResults), pCtx.plan.Searches)
		return err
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

// withinBudget keeps the results whose text fits in budget characters, best
// first; one that does not fit is left out and the next ones are tried. The
// first result is always kept; budget <= 0 keeps all.
func withinBudget(results []*vectorstore.SearchResult, budget int) []*vectorstore.SearchResult {
	if budget <= 0 {
		return results
	}
	used := 0
	var kept []*vectorstore.SearchResult
	for i, r := range results {
		if i > 0 && used+len(r.Content) > budget {
			continue
		}
		used += len(r.Content)
		kept = append(kept, r)
	}
	return kept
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
		contextBuilder.WriteString(sourceHeader(i+1, pCtx.docTitles[r.DocumentID], r))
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

	done := false
	for chunk := range stream {
		if chunk.Error != nil {
			return chunk.Error
		}
		done = done || chunk.Done

		if chunk.Content != "" {
			pCtx.response.WriteString(chunk.Content)
			pCtx.eventBus.Emit(ctx, event.Event{
				Type: event.EventChatStream,
				Data: event.StreamData{Content: chunk.Content, Done: false},
			})
		}
	}

	if !done && ctx.Err() != nil {
		return ctx.Err() // some providers end a cancelled stream without an error
	}
	return nil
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
		section, page := sourcePlace(r)
		refs = append(refs, event.ReferenceItem{
			Content:         truncate(firstNonEmpty(r.Hit, r.Content), 400),
			DocumentID:      r.DocumentID,
			DocumentTitle:   title,
			KnowledgeBaseID: r.KnowledgeBaseID,
			ChunkID:         r.ChunkID,
			ChunkIndex:      r.ChunkIndex,
			Page:            page,
			Section:         section,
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
	// The session first: from then on a running answer can't be saved into it.
	if err := s.sessionRepo.Delete(ctx, sessionID); err != nil {
		return err
	}
	return s.messageRepo.DeleteBySessionID(ctx, sessionID)
}
