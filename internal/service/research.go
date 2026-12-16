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
	Query          string `json:"query"`
	Model          string `json:"model,omitempty"`
	Provider       string `json:"provider,omitempty"`
	SearchProvider string `json:"search_provider,omitempty"`
}

type researchPipelineContext struct {
	request       *ResearchRequest
	searchResults []websearch.Result
	formattedCtx  string
	response      strings.Builder
	eventBus      *event.EventBus
}

func (s *ResearchService) StreamResearch(ctx context.Context, req *ResearchRequest, eventBus *event.EventBus) error {
	pCtx := &researchPipelineContext{
		request:  req,
		eventBus: eventBus,
	}

	// Stage 1: Emit "searching" thinking event
	eventBus.Emit(ctx, event.Event{
		Type: event.EventThinking,
		Data: event.StreamData{Content: "Searching the web...", Done: false},
	})

	// Stage 2: Web search
	searcher := s.resolveSearcher(req.SearchProvider)
	if searcher == nil {
		return fmt.Errorf("no web search provider available")
	}
	results, err := searcher.Search(ctx, req.Query, s.config.Research.MaxResults)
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
	s.formatResearchContext(pCtx)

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

	messages := []llm.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: pCtx.formattedCtx},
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

func (s *ResearchService) getLLMClient(ctx context.Context, provider string) llm.Client {
	return llm.ResolveContext(ctx, s.llmClients, provider)
}
