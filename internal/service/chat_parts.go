package service

import (
	"context"
	"strings"
	"sync"

	"github.com/salman/knowledge-base/internal/trace"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

const (
	// maxSearches caps the parts of one question that are searched for.
	maxSearches = 3
	// keptPerSearch is how many of each part's best hits always reach the
	// answer model.
	keptPerSearch = 2
)

// cleanSearches returns the planner's searches without blanks and repeats, at
// most maxSearches; nil unless at least two are left.
func cleanSearches(searches []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, q := range searches {
		q = strings.Join(strings.Fields(q), " ")
		if key := strings.ToLower(q); q != "" && !seen[key] && len(out) < maxSearches {
			seen[key] = true
			out = append(out, q)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// searchParts searches for each part of a question at once. It returns the
// fused hits and the best ones of each part. A failed search is an error only
// when the others find nothing.
func (s *ChatService) searchParts(ctx context.Context, searches, kbIDs, docIDs []string, topK int) (fused, best []*vectorstore.SearchResult, err error) {
	lists := make([][]*vectorstore.SearchResult, len(searches))
	errs := make([]error, len(searches))
	var wg sync.WaitGroup
	for i, q := range searches {
		wg.Go(func() {
			lists[i], errs[i] = s.searchSvc.HybridSearchInDocs(ctx, q, kbIDs, docIDs, topK)
		})
	}
	wg.Wait()

	for i, e := range errs {
		if e != nil {
			trace.Logf(ctx, "Search for %q failed: %v", searches[i], e)
			err = e
		}
	}
	best = bestOfEach(lists)
	if len(best) > 0 {
		err = nil
	}
	fused = fuseRRF(lists...)
	if len(fused) > topK {
		fused = fused[:topK]
	}
	return keepFirst(fused, best), best, err
}

// bestOfEach returns the first keptPerSearch hits of every list: all the
// first ones, then all the second ones, each chunk once.
func bestOfEach(lists [][]*vectorstore.SearchResult) []*vectorstore.SearchResult {
	var out []*vectorstore.SearchResult
	for rank := range keptPerSearch {
		for _, list := range lists {
			if rank < len(list) {
				out = append(out, list[rank])
			}
		}
	}
	return deduplicateResults(out)
}

// keepFirst moves the hits in first to the front of results, adding those
// that are missing.
func keepFirst(results, first []*vectorstore.SearchResult) []*vectorstore.SearchResult {
	if len(first) == 0 {
		return results
	}
	return deduplicateResults(append(append([]*vectorstore.SearchResult(nil), first...), results...))
}
