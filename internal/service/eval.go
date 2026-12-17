package service

import (
	"context"
	"strings"
	"sync"
	"unicode"

	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// EvalMetrics holds aggregate retrieval metrics for a single pipeline stage.
type EvalMetrics struct {
	Evaluated    int     `json:"evaluated"`
	HitAt1       int     `json:"hit_at_1"`
	HitAt3       int     `json:"hit_at_3"`
	HitAt5       int     `json:"hit_at_5"`
	MRR          float64 `json:"mrr"`
	PrecisionAt5 float64 `json:"precision_at_5"`
}

type EvalQueryResult struct {
	Query                     string   `json:"query"`
	Retrieved                 int      `json:"retrieved"`
	FirstRelevantRank         int      `json:"first_relevant_rank"`
	RerankedFirstRelevantRank int      `json:"reranked_first_relevant_rank,omitempty"`
	Relevant                  bool     `json:"relevant"`
	Preview                   []string `json:"preview,omitempty"`
	Error                     string   `json:"error,omitempty"`
}

// EvalReport contains side-by-side metrics for the retrieval stage (before
// reranking) and, when a reranker is available, the reranked stage.
type EvalReport struct {
	TotalQueries int               `json:"total_queries"`
	Skipped      int               `json:"skipped"`
	Retrieval    EvalMetrics       `json:"retrieval"`
	Reranked     *EvalMetrics      `json:"reranked,omitempty"`
	Results      []EvalQueryResult `json:"results"`
}

// RunEval runs the golden dataset through retrieval and, optionally, reranking.
// Passing a nil reranker reports retrieval-only metrics.
func RunEval(
	ctx context.Context,
	searchSvc *SearchService,
	rerankSvc *RerankService,
	dataset evaldata.Dataset,
	topK int,
	fallbackKBIDs []string,
) (*EvalReport, error) {
	if topK <= 0 {
		topK = 5
	}

	report := &EvalReport{
		TotalQueries: len(dataset.Queries),
		Results:      make([]EvalQueryResult, len(dataset.Queries)),
	}

	type outcome struct {
		idx         int
		result      EvalQueryResult
		evaluated   bool
		relFirst    int
		relAt5      int
		rerankFirst int
		rerankAt5   int
	}

	const maxConcurrent = 4
	sem := make(chan struct{}, maxConcurrent)
	outcomes := make([]outcome, len(dataset.Queries))
	var wg sync.WaitGroup

	for idx, q := range dataset.Queries {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, q evaldata.EvalQuery) {
			defer wg.Done()
			defer func() { <-sem }()

			kbIDs := q.KnowledgeBaseIDs
			if len(kbIDs) == 0 {
				kbIDs = dataset.DefaultKBIDs
			}
			if len(kbIDs) == 0 {
				kbIDs = fallbackKBIDs
			}

			o := outcome{idx: idx, result: EvalQueryResult{Query: q.Query}}
			if len(kbIDs) == 0 {
				o.result.Error = "no knowledge base ids configured"
				outcomes[idx] = o
				return
			}

			results, err := searchSvc.HybridSearch(ctx, q.Query, kbIDs, topK)
			if err != nil {
				o.result.Error = err.Error()
				outcomes[idx] = o
				return
			}

			o.result.Retrieved = len(results)
			for i, r := range results {
				if i < 3 {
					o.result.Preview = append(o.result.Preview, truncate(r.Content, 180))
				}
			}

			o.relFirst, o.relAt5 = evaluateResults(results, q.Evidence)
			o.result.FirstRelevantRank = o.relFirst
			o.result.Relevant = o.relFirst > 0

			if rerankSvc != nil && len(results) > 0 {
				reranked, rerankErr := rerankSvc.Rerank(ctx, q.Query, results)
				if rerankErr == nil && len(reranked) > 0 {
					o.rerankFirst, o.rerankAt5 = evaluateResults(reranked, q.Evidence)
					o.result.RerankedFirstRelevantRank = o.rerankFirst
				}
			}

			o.evaluated = true
			outcomes[idx] = o
		}(idx, q)
	}
	wg.Wait()

	retrieval := EvalMetrics{}
	reranked := EvalMetrics{}

	for _, o := range outcomes {
		report.Results[o.idx] = o.result
		if !o.evaluated {
			report.Skipped++
			continue
		}

		retrieval.Evaluated++
		accumulate(&retrieval, o.relFirst, o.relAt5)

		if rerankSvc != nil {
			reranked.Evaluated++
			accumulate(&reranked, o.rerankFirst, o.rerankAt5)
		}
	}

	finalize(&retrieval)
	report.Retrieval = retrieval
	if rerankSvc != nil {
		finalize(&reranked)
		report.Reranked = &reranked
	}

	return report, nil
}

func evaluateResults(results []*vectorstore.SearchResult, evidence []string) (firstRank int, relevantAt5 int) {
	for i, r := range results {
		if isRelevant(r.Content, evidence) {
			if firstRank == 0 {
				firstRank = i + 1
			}
			if i < 5 {
				relevantAt5++
			}
		}
	}
	return firstRank, relevantAt5
}

func accumulate(m *EvalMetrics, firstRank, relevantAt5 int) {
	if firstRank > 0 {
		m.MRR += 1.0 / float64(firstRank)
		if firstRank <= 1 {
			m.HitAt1++
		}
		if firstRank <= 3 {
			m.HitAt3++
		}
		if firstRank <= 5 {
			m.HitAt5++
		}
	}
	m.PrecisionAt5 += float64(relevantAt5) / 5.0
}

func finalize(m *EvalMetrics) {
	if m.Evaluated > 0 {
		m.MRR = m.MRR / float64(m.Evaluated)
		m.PrecisionAt5 = m.PrecisionAt5 / float64(m.Evaluated)
	}
}

func isRelevant(content string, evidence []string) bool {
	normalizedContent := normalizeText(content)
	for _, e := range evidence {
		if e != "" && strings.Contains(normalizedContent, normalizeText(e)) {
			return true
		}
	}
	return false
}

// normalizeText lowercases, strips punctuation, and collapses whitespace so
// evidence matches tolerate formatting differences like "2020 - 2022" vs
// "2020-2022".
func normalizeText(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
