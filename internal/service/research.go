package service

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

type ResearchService struct {
	searchers       map[string]websearch.Searcher
	defaultProvider string
	llmClients      map[llm.Provider]llm.Client
	config          *config.Config
}

func NewResearchService(
	searchers map[string]websearch.Searcher,
	defaultProvider string,
	llmClients map[llm.Provider]llm.Client,
	cfg *config.Config,
) *ResearchService {
	return &ResearchService{
		searchers:       searchers,
		defaultProvider: defaultProvider,
		llmClients:      llmClients,
		config:          cfg,
	}
}

type ResearchRequest struct {
	Query          string        `json:"query"`
	Model          string        `json:"model,omitempty"`
	Provider       string        `json:"provider,omitempty"`
	SearchProvider string        `json:"search_provider,omitempty"`
	History        []llm.Message `json:"history,omitempty"`
}

// maxResearchHistory caps how many prior messages of a research thread are
// sent back to the model, keeping follow-ups cheap.
const maxResearchHistory = 8

// maxResearchMessageLen bounds each history message (the endpoint is public).
const maxResearchMessageLen = 4000

type researchPipelineContext struct {
	request       *ResearchRequest
	history       []llm.Message
	searchQuery   string
	searchResults []websearch.Result
	formattedCtx  string
	response      strings.Builder
	eventBus      *event.EventBus
}

func (s *ResearchService) StreamResearch(ctx context.Context, req *ResearchRequest, eventBus *event.EventBus) error {
	req.Provider, req.Model = applyPreferences(ctx, s.llmClients, req.Provider, req.Model)

	pCtx := &researchPipelineContext{
		request:     req,
		history:     sanitizeHistory(req.History),
		searchQuery: req.Query,
		eventBus:    eventBus,
	}

	// Stage 1: Resolve follow-up questions into a standalone search query
	if len(pCtx.history) > 0 {
		emitThinking(ctx, eventBus, "Understanding your follow-up")
		if rewritten, err := s.rewriteQuery(ctx, pCtx); err != nil {
			log.Printf("Research query rewrite failed (using original): %v", err)
		} else if rewritten != "" {
			pCtx.searchQuery = rewritten
		}
	}

	// Stage 2: Web search
	searcher := s.resolveSearcher(req.SearchProvider)
	if searcher == nil {
		return fmt.Errorf("no web search provider available")
	}
	emitThinking(ctx, eventBus, fmt.Sprintf("Searching the web for “%s”", truncate(pCtx.searchQuery, 80)))
	results, err := searcher.Search(ctx, pCtx.searchQuery, s.config.Research.MaxResults)
	if err != nil {
		log.Printf("Web search failed: %v", err)
		return fmt.Errorf("web search: %w", err)
	}
	pCtx.searchResults = results

	// Stage 3: Emit search sources
	if len(results) > 0 {
		sources := make([]event.WebSource, 0, len(results))
		for _, r := range results {
			sources = append(sources, event.WebSource{
				Title:   r.Title,
				URL:     r.URL,
				Snippet: truncate(r.Content, 200),
			})
		}
		eventBus.Emit(ctx, event.Event{
			Type: event.EventWebSources,
			Data: event.WebSourceData{Sources: sources},
		})
	}

	// Stage 4: Format context with search results
	if len(results) > 0 {
		emitThinking(ctx, eventBus, fmt.Sprintf("Reading %d sources", len(results)))
	}
	s.formatResearchContext(pCtx)
	emitThinking(ctx, eventBus, "Writing the answer")

	// Stage 5: Stream LLM response
	if err := s.streamGenerate(ctx, pCtx); err != nil {
		return fmt.Errorf("generate: %w", err)
	}

	return nil
}

func (s *ResearchService) resolveSearcher(provider string) websearch.Searcher {
	if provider != "" {
		if searcher, ok := s.searchers[provider]; ok {
			return searcher
		}
	}
	if searcher, ok := s.searchers[s.defaultProvider]; ok {
		return searcher
	}
	for _, searcher := range s.searchers {
		return searcher
	}
	return nil
}

func (s *ResearchService) formatResearchContext(pCtx *researchPipelineContext) {
	var builder strings.Builder
	for i, r := range pCtx.searchResults {
		builder.WriteString(fmt.Sprintf("--- Source [%d] ---\n", i+1))
		builder.WriteString(fmt.Sprintf("Title: %s\n", r.Title))
		builder.WriteString(fmt.Sprintf("URL: %s\n", r.URL))
		builder.WriteString(r.Content)
		builder.WriteString("\n\n")
	}

	template := s.config.Prompts.ResearchContext
	if template == "" {
		template = "## Web Search Results\n{{.SearchResults}}\n\n## Question\n{{.Question}}\n\nAnswer based on the search results."
	}
	template = strings.Replace(template, "{{.SearchResults}}", builder.String(), 1)
	template = strings.Replace(template, "{{.Question}}", pCtx.request.Query, 1)
	pCtx.formattedCtx = template
}

func (s *ResearchService) streamGenerate(ctx context.Context, pCtx *researchPipelineContext) error {
	llmClient := s.getLLMClient(ctx, pCtx.request.Provider)
	if llmClient == nil {
		return fmt.Errorf("no LLM client available")
	}

	systemPrompt := s.config.Prompts.ResearchSystem
	if systemPrompt == "" {
		systemPrompt = "You are a research assistant. Synthesize web search results into comprehensive answers. Cite sources using [1], [2], etc."
	}

	messages := []llm.Message{{Role: "system", Content: systemPrompt}}
	messages = append(messages, pCtx.history...)
	messages = append(messages, llm.Message{Role: "user", Content: pCtx.formattedCtx})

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

// rewriteQuery turns a follow-up ("what about its price?") into a standalone
// web search query using the conversation so far.
func (s *ResearchService) rewriteQuery(ctx context.Context, pCtx *researchPipelineContext) (string, error) {
	prompt := s.config.Prompts.Rewrite
	if prompt == "" {
		return "", nil
	}
	var history strings.Builder
	for _, msg := range pCtx.history {
		role := "User"
		if msg.Role == "assistant" {
			role = "Assistant"
		}
		history.WriteString(fmt.Sprintf("%s: %s\n", role, truncate(msg.Content, 1500)))
	}
	prompt = strings.Replace(prompt, "{{.History}}", history.String(), 1)
	prompt = strings.Replace(prompt, "{{.Question}}", pCtx.request.Query, 1)

	llmClient := s.getLLMClient(ctx, pCtx.request.Provider)
	if llmClient == nil {
		return "", fmt.Errorf("no LLM client available")
	}
	resp, err := llmClient.Chat(ctx, []llm.Message{{Role: "user", Content: prompt}},
		llm.Options{Model: pCtx.request.Model, Temperature: 0.1, MaxTokens: 128})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp), nil
}

// sanitizeHistory keeps only well-formed user/assistant turns from the client,
// strips follow-up suggestion blocks and caps the length.
func sanitizeHistory(history []llm.Message) []llm.Message {
	out := make([]llm.Message, 0, len(history))
	for _, m := range history {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		content := strings.TrimSpace(StripFollowups(m.Content))
		if content == "" {
			continue
		}
		out = append(out, llm.Message{Role: m.Role, Content: truncate(content, maxResearchMessageLen)})
	}
	if len(out) > maxResearchHistory {
		out = out[len(out)-maxResearchHistory:]
	}
	// The history must not end on a user turn: the new question follows it.
	for len(out) > 0 && out[len(out)-1].Role == "user" {
		out = out[:len(out)-1]
	}
	return out
}

func (s *ResearchService) getLLMClient(ctx context.Context, provider string) llm.Client {
	return llm.ResolveContext(ctx, s.llmClients, provider)
}
