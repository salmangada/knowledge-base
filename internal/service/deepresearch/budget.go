package deepresearch

import (
	"sync"

	"github.com/salman/knowledge-base/internal/config"
)

type Resource int

const (
	ResLLM Resource = iota
	ResWebSearch
	ResKBSearch
	ResPage
)

// Budget enforces hard per-run caps on resource use.
type Budget struct {
	mu     sync.Mutex
	caps   [4]int
	used   [4]int
	capped bool
}

func NewBudget(cfg config.DeepResearchConfig) *Budget {
	return &Budget{caps: [4]int{
		ResLLM:       cfg.MaxLLMCalls,
		ResWebSearch: cfg.MaxWebSearches,
		ResKBSearch:  cfg.MaxKBSearches,
		ResPage:      cfg.MaxPages,
	}}
}

// Take reserves one unit of r. It returns false and marks the run capped when
// the cap is reached.
func (b *Budget) Take(r Resource) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used[r] >= b.caps[r] {
		b.capped = true
		return false
	}
	b.used[r]++
	return true
}

func (b *Budget) Snapshot() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Stats{
		WebSearches: b.used[ResWebSearch],
		KBSearches:  b.used[ResKBSearch],
		PagesRead:   b.used[ResPage],
		LLMCalls:    b.used[ResLLM],
		Capped:      b.capped,
	}
}
