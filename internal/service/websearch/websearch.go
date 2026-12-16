package websearch

import (
	"context"
	"fmt"

	"github.com/salman/knowledge-base/internal/config"
)

// Result represents a single search result from any provider.
type Result struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Content string `json:"content"`
}

// Searcher is the interface all web search providers implement.
type Searcher interface {
	Search(ctx context.Context, query string, maxResults int) ([]Result, error)
}

// NewSearcher creates a Searcher based on the configured provider.
func NewSearcher(cfg config.ResearchConfig) (Searcher, error) {
	switch cfg.SearchProvider {
	case "tavily":
		if cfg.TavilyAPIKey == "" {
			return nil, fmt.Errorf("TAVILY_API_KEY not set")
		}
		return NewTavilySearcher(cfg.TavilyAPIKey), nil
	case "serpapi":
		if cfg.SerpAPIKey == "" {
			return nil, fmt.Errorf("SERPAPI_KEY not set")
		}
		return NewSerpAPISearcher(cfg.SerpAPIKey), nil
	default:
		return nil, fmt.Errorf("unsupported search provider: %s", cfg.SearchProvider)
	}
}

// AvailableSearchers returns every provider that has a configured API key,
// keyed by provider name. It is used to support per-request provider selection.
func AvailableSearchers(cfg config.ResearchConfig) map[string]Searcher {
	searchers := map[string]Searcher{}
	if cfg.TavilyAPIKey != "" {
		searchers["tavily"] = NewTavilySearcher(cfg.TavilyAPIKey)
	}
	if cfg.SerpAPIKey != "" {
		searchers["serpapi"] = NewSerpAPISearcher(cfg.SerpAPIKey)
	}
	return searchers
}
