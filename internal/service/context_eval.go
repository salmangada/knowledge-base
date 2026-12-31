package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// ContextMetrics scores the passages a lookup sends to the answer model.
type ContextMetrics struct {
	Evaluated int `json:"evaluated"`
	// Hits is the number of questions whose evidence is in the final context.
	Hits int `json:"hits"`
	// HitAt20 and HitAt50 count the questions whose evidence the search
	// finds that deep: what a reranker could still bring up.
	HitAt20 int `json:"hit_at_20"`
	HitAt50 int `json:"hit_at_50"`
	// AvgChars is the average context size.
	AvgChars int `json:"avg_chars"`
	// RepeatedShare is the average fraction of the context sent twice.
	RepeatedShare float64 `json:"repeated_share"`
}

// ScoreContext runs every question through the chat's own lookup steps
// (search, passage assembly, top-K, budget) and adds to report whether the
// evidence is in what the answer model would get. It calls no chat model and
// no reranker.
func (s *ChatService) ScoreContext(ctx context.Context, dataset evaldata.Dataset, report *EvalReport) error {
	const deep = 50
	var m ContextMetrics
	var chars int
	for i, q := range dataset.Queries {
		pCtx := &chatPipelineContext{
			request:        &ChatRequest{Query: q.Query, KnowledgeBaseIDs: evalKBIDs(q, dataset, nil)},
			rewrittenQuery: q.Query,
		}
		if err := s.search(ctx, pCtx); err != nil {
			return fmt.Errorf("%q: %w", q.Query, err)
		}
		pCtx.rerankResults = pCtx.searchResults
		s.assembleContext(ctx, pCtx)

		hit := false
		for _, r := range pCtx.rerankResults {
			hit = hit || isRelevant(r.Content, q.Evidence)
			chars += len(r.Content)
		}
		if hit {
			m.Hits++
		}
		if i < len(report.Results) {
			report.Results[i].ContextHit = hit
		}
		m.RepeatedShare += repeatedShare(pCtx.rerankResults)

		candidates, err := s.searchSvc.HybridSearch(ctx, q.Query, pCtx.request.KnowledgeBaseIDs, deep)
		if err != nil {
			return fmt.Errorf("%q: %w", q.Query, err)
		}
		for rank, r := range candidates {
			if isRelevant(r.Content, q.Evidence) {
				m.HitAt50++
				if rank < 20 {
					m.HitAt20++
				}
				break
			}
		}
		m.Evaluated++
	}
	if m.Evaluated > 0 {
		m.AvgChars = chars / m.Evaluated
		m.RepeatedShare /= float64(m.Evaluated)
	}
	report.Context = &m
	return nil
}

// repeatedShare is the fraction of the results' runs of 8 words that already
// appeared earlier in them.
func repeatedShare(results []*vectorstore.SearchResult) float64 {
	const run = 8
	seen := map[string]bool{}
	total, repeated := 0, 0
	for _, r := range results {
		words := strings.Fields(normalizeText(r.Content))
		for i := 0; i+run <= len(words); i++ {
			key := strings.Join(words[i:i+run], " ")
			total++
			if seen[key] {
				repeated++
			}
			seen[key] = true
		}
	}
	if total == 0 {
		return 0
	}
	return float64(repeated) / float64(total)
}
