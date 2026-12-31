package service

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// ContextMetrics scores the passages a lookup sends to the answer model.
type ContextMetrics struct {
	Evaluated int `json:"evaluated"`
	// Hits is the number of questions with all their facts in the final context.
	Hits int `json:"hits"`
	// Recall is the average share of a question's facts in the final context.
	Recall float64 `json:"recall"`
	// HitAt20 and HitAt50 count the questions whose facts the search finds
	// that deep: what a reranker could still bring up. Set by ScoreDepth.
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

// ScoreContext runs every question that has evidence through the chat's own
// lookup steps (search, passage assembly, top-K, budget) and adds to report
// how much of it is in what the answer model would get. It calls no chat
// model and no reranker. A question that fails is left out; the first error is
// returned with the others scored.
func (s *ChatService) ScoreContext(ctx context.Context, dataset evaldata.Dataset, fallbackKBIDs []string, report *EvalReport) error {
	type score struct {
		rankScore
		chars    int
		repeated float64
	}
	scores, err := forEachScored(dataset, report, func(q evaldata.EvalQuery, facts []evaldata.StringList) (*score, error) {
		passages, err := s.evalContext(ctx, q.Query, nil, evalKBIDs(q, dataset, fallbackKBIDs))
		if err != nil {
			return nil, err
		}
		o := &score{rankScore: evaluateResults(passages, facts), repeated: repeatedShare(passages)}
		for _, r := range passages {
			o.chars += len(r.Content)
		}
		return o, nil
	})

	var m ContextMetrics
	var chars int
	for i, o := range scores {
		if o == nil {
			continue
		}
		m.Evaluated++
		m.Recall += o.recall
		m.RepeatedShare += o.repeated
		chars += o.chars
		if o.rank > 0 {
			m.Hits++
			if i < len(report.Results) {
				report.Results[i].ContextHit = true
			}
		}
	}
	if m.Evaluated > 0 {
		m.AvgChars = chars / m.Evaluated
		m.RepeatedShare /= float64(m.Evaluated)
		m.Recall /= float64(m.Evaluated)
	}
	if partErr := s.scoreTwoPart(ctx, dataset, &m); err == nil {
		err = partErr
	}
	report.Context = &m
	report.scoreTypes()
	return err
}

// ScoreDepth adds to the context score how many questions a deeper search
// finds: what a reranker could work with.
func (s *ChatService) ScoreDepth(ctx context.Context, dataset evaldata.Dataset, fallbackKBIDs []string, report *EvalReport) error {
	const deep = 50
	scores, err := forEachScored(dataset, report, func(q evaldata.EvalQuery, facts []evaldata.StringList) (*rankScore, error) {
		results, err := s.searchSvc.HybridSearch(ctx, q.Query, evalKBIDs(q, dataset, fallbackKBIDs), deep)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", q.Query, err)
		}
		score := evaluateResults(results, facts)
		return &score, nil
	})
	if report.Context == nil {
		report.Context = &ContextMetrics{}
	}
	for _, o := range scores {
		if o == nil || o.rank == 0 {
			continue
		}
		report.Context.HitAt50++
		if o.rank <= 20 {
			report.Context.HitAt20++
		}
	}
	return err
}

// forEachScored runs score for every question that has evidence and was
// searched, a few at once. A failed one stays nil; the first error is returned.
func forEachScored[T any](dataset evaldata.Dataset, report *EvalReport, score func(evaldata.EvalQuery, []evaldata.StringList) (*T, error)) ([]*T, error) {
	const maxConcurrent = 4
	scores := make([]*T, len(dataset.Queries))
	errs := make([]error, len(dataset.Queries))
	sem := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	for i, q := range dataset.Queries {
		facts := q.RequiredFacts()
		if len(facts) == 0 || i < len(report.Results) && report.Results[i].Error != "" {
			continue
		}
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			scores[i], errs[i] = score(q, facts)
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return scores, err
		}
	}
	return scores, nil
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
