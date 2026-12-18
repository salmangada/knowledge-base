package deepresearch

import (
	"context"

	"github.com/salman/knowledge-base/internal/service/websearch"
	"github.com/salman/knowledge-base/internal/service/websearch/fetch"
)

// WebSearcher runs a web search through the configured provider.
type WebSearcher interface {
	Name() string // display name, e.g. "Brave"
	Search(ctx context.Context, q string, o websearch.Options) ([]websearch.Result, error)
}

// KBHit is one knowledge-base chunk with its document and KB names resolved.
type KBHit struct {
	ChunkID, DocumentID, KBID, DocumentTitle, KBName, Content string
	Score                                                     float64
}

// KBSearcher searches the caller's knowledge bases.
type KBSearcher interface {
	Search(ctx context.Context, query string, kbIDs []string, topK int) ([]KBHit, error)
}

// Ranker scores passages against a query. It never errors.
type Ranker interface {
	Score(ctx context.Context, query string, passages []string) []float64
}

// PageFetcher downloads and extracts a web page.
type PageFetcher interface {
	Fetch(ctx context.Context, url string) (*fetch.Page, error)
}

// Emitter publishes progress events for a run.
type Emitter interface {
	Emit(ctx context.Context, typ string, data any)
}
