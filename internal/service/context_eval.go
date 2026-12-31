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
	// TwoPart questions need evidence for both halves. TwoPartHits have it
	// with a search per half, TwoPartOneSearch with a single search.
	TwoPart          int      `json:"two_part,omitempty"`
	TwoPartHits      int      `json:"two_part_hits,omitempty"`
	TwoPartOneSearch int      `json:"two_part_one_search,omitempty"`
	TwoPartMissed    []string `json:"two_part_missed,omitempty"`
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
		kbIDs := evalKBIDs(q, dataset, nil)
		passages, err := s.evalContext(ctx, q.Query, nil, kbIDs)
		if err != nil {
			return err
		}
		hit := anyRelevant(passages, q.Evidence)
		for _, r := range passages {
			chars += len(r.Content)
		}
		if hit {
			m.Hits++
		}
		if i < len(report.Results) {
			report.Results[i].ContextHit = hit
		}
		m.RepeatedShare += repeatedShare(passages)

		candidates, err := s.searchSvc.HybridSearch(ctx, q.Query, kbIDs, deep)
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
	if err := s.scoreTwoPart(ctx, dataset, &m); err != nil {
		return err
	}
	report.Context = &m
	return nil
}

// scoreTwoPart counts the two-part questions whose context has the evidence
// of every part, with a search per part and with one search for all.
func (s *ChatService) scoreTwoPart(ctx context.Context, dataset evaldata.Dataset, m *ContextMetrics) error {
	for _, q := range dataset.TwoPart {
		var searches []string
		for _, p := range q.Parts {
			searches = append(searches, p.Search)
		}
		complete := func(searches []string) (bool, error) {
			passages, err := s.evalContext(ctx, q.Query, searches, dataset.DefaultKBIDs)
			for _, p := range q.Parts {
				if !anyRelevant(passages, p.Evidence) {
					return false, err
				}
			}
			return true, err
		}
		each, err := complete(searches)
		if err != nil {
			return err
		}
		one, err := complete(nil)
		if err != nil {
			return err
		}
		m.TwoPart++
		if each {
			m.TwoPartHits++
		} else {
			m.TwoPartMissed = append(m.TwoPartMissed, q.Query)
		}
		if one {
			m.TwoPartOneSearch++
		}
	}
	return nil
}

// evalContext returns the passages a lookup for query (split into searches,
// if any) would send to the answer model, without a reranker.
func (s *ChatService) evalContext(ctx context.Context, query string, searches, kbIDs []string) ([]*vectorstore.SearchResult, error) {
	pCtx := &chatPipelineContext{
		request:        &ChatRequest{Query: query, KnowledgeBaseIDs: kbIDs},
		plan:           &QueryPlan{Op: PlanLookup, Query: query, Searches: searches},
		rewrittenQuery: query,
	}
	if err := s.search(ctx, pCtx); err != nil {
		return nil, fmt.Errorf("%q: %w", query, err)
	}
	pCtx.rerankResults = pCtx.searchResults
	s.assembleContext(ctx, pCtx)
	return pCtx.rerankResults, nil
}

func anyRelevant(passages []*vectorstore.SearchResult, evidence []string) bool {
	for _, r := range passages {
		if isRelevant(r.Content, evidence) {
			return true
		}
	}
	return false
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
