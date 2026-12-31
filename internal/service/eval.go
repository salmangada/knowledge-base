package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"unicode"

	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/repository"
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
	NDCGAt5      float64 `json:"ndcg_at_5"`
	MAP          float64 `json:"map"`
}

type EvalQueryResult struct {
	Query                     string   `json:"query"`
	Retrieved                 int      `json:"retrieved"`
	FirstRelevantRank         int      `json:"first_relevant_rank"`
	RerankedFirstRelevantRank int      `json:"reranked_first_relevant_rank,omitempty"`
	Relevant                  bool     `json:"relevant"`
	ContextHit                bool     `json:"context_hit,omitempty"` // set by ScoreContext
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
	Context      *ContextMetrics   `json:"context,omitempty"` // set by ScoreContext
	Results      []EvalQueryResult `json:"results"`
}

// ErrNoEvalKBs means an evaluation is left with no knowledge base the caller owns.
var ErrNoEvalKBs = errors.New("No knowledge bases selected")

// ScopeEval restricts an evaluation to userID's own knowledge bases. Ids the
// user does not own are dropped silently from the requested ids, the dataset
// default and every query. With no requested ids the fallback is all of the
// user's knowledge bases. ErrNoEvalKBs means no query can reach any.
func ScopeEval(ctx context.Context, kbs repository.KnowledgeBaseRepository, userID string, dataset evaldata.Dataset, requested []string) (evaldata.Dataset, []string, error) {
	all := append(append([]string{}, requested...), dataset.DefaultKBIDs...)
	for _, q := range dataset.Queries {
		all = append(all, q.KnowledgeBaseIDs...)
	}
	owned, err := OwnedKBIDs(ctx, kbs, userID, all)
	if err != nil {
		return evaldata.Dataset{}, nil, err
	}
	isOwned := make(map[string]bool, len(owned))
	for _, id := range owned {
		isOwned[id] = true
	}
	keep := func(ids []string) []string {
		var out []string
		for _, id := range uniqueIDs(ids) {
			if isOwned[id] {
				out = append(out, id)
			}
		}
		return out
	}

	scoped := evaldata.Dataset{DefaultKBIDs: keep(dataset.DefaultKBIDs), Queries: make([]evaldata.EvalQuery, len(dataset.Queries))}
	reachable := len(scoped.DefaultKBIDs) > 0
	for i, q := range dataset.Queries {
		q.KnowledgeBaseIDs = keep(q.KnowledgeBaseIDs)
		scoped.Queries[i] = q
		reachable = reachable || len(q.KnowledgeBaseIDs) > 0
	}

	var fallback []string
	if len(uniqueIDs(requested)) > 0 {
		fallback = keep(requested)
	} else if fallback, err = UserKBIDs(ctx, kbs, userID); err != nil {
		return evaldata.Dataset{}, nil, err
	}
	if !reachable && len(fallback) == 0 {
		return evaldata.Dataset{}, nil, ErrNoEvalKBs
	}
	return scoped, fallback, nil
}

// EvalSearchedKBIDs lists, in first-use order, the knowledge bases a run
// searches: each query's own ids, else the dataset default, else fallback
// (the same choice RunEval makes per query).
func EvalSearchedKBIDs(dataset evaldata.Dataset, fallbackKBIDs []string) []string {
	var all []string
	for _, q := range dataset.Queries {
		all = append(all, evalKBIDs(q, dataset, fallbackKBIDs)...)
	}
	return uniqueIDs(all)
}

// evalKBIDs is where one question is searched: its own knowledge bases, else
// the dataset default, else fallback.
func evalKBIDs(q evaldata.EvalQuery, dataset evaldata.Dataset, fallback []string) []string {
	if len(q.KnowledgeBaseIDs) > 0 {
		return q.KnowledgeBaseIDs
	}
	if len(dataset.DefaultKBIDs) > 0 {
		return dataset.DefaultKBIDs
	}
	return fallback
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

	// The reranked stage measures the cross-encoder only. Without one that
	// answers, the report has search metrics alone: falling back to the chat
	// model would make one paid call per question.
	if rerankSvc != nil && !rerankSvc.CrossEncoderAvailable(ctx) {
		log.Printf("Eval: cross-encoder reranker unavailable; reporting search metrics only")
		rerankSvc = nil
	}

	type outcome struct {
		idx         int
		result      EvalQueryResult
		evaluated   bool
		relFirst    int
		relAt5      int
		relNDCG     float64
		relAP       float64
		rerankFirst int
		rerankAt5   int
		rerankNDCG  float64
		rerankAP    float64
	}

	const maxConcurrent = 4
	sem := make(chan struct{}, maxConcurrent)
	outcomes := make([]outcome, len(dataset.Queries))
	var wg sync.WaitGroup

	// Stop the run on an error every question would hit.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var stopOnce sync.Once
	var stopErr error

	for idx, q := range dataset.Queries {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, q evaldata.EvalQuery) {
			defer wg.Done()
			defer func() { <-sem }()

			kbIDs := evalKBIDs(q, dataset, fallbackKBIDs)
			o := outcome{idx: idx, result: EvalQueryResult{Query: q.Query}}
			if len(kbIDs) == 0 {
				o.result.Error = "no knowledge base ids configured"
				outcomes[idx] = o
				return
			}

			candidateTopK := topK * 4
			if candidateTopK > 40 {
				candidateTopK = 40
			}
			results, err := searchSvc.HybridSearch(ctx, q.Query, kbIDs, candidateTopK)
			if err != nil {
				if failsEveryQuery(err) {
					stopOnce.Do(func() { stopErr = err; cancel() })
				}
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

			retrievalSlice := results
			if len(retrievalSlice) > topK {
				retrievalSlice = retrievalSlice[:topK]
			}
			o.relFirst, o.relAt5, o.relNDCG, o.relAP = evaluateResults(retrievalSlice, q.Evidence)
			o.result.FirstRelevantRank = o.relFirst
			o.result.Relevant = o.relFirst > 0

			if rerankSvc != nil && len(results) > 0 {
				reranked, rerankErr := rerankSvc.RerankCrossEncoderOnly(ctx, q.Query, results)
				if rerankErr != nil || len(reranked) == 0 {
					// Scored as unchanged rather than as a miss.
					reranked = results
				}
				if len(reranked) > topK {
					reranked = reranked[:topK]
				}
				o.rerankFirst, o.rerankAt5, o.rerankNDCG, o.rerankAP = evaluateResults(reranked, q.Evidence)
				o.result.RerankedFirstRelevantRank = o.rerankFirst
			}

			o.evaluated = true
			outcomes[idx] = o
		}(idx, q)
	}
	wg.Wait()
	if stopErr != nil {
		return nil, fmt.Errorf("Evaluation stopped: %w", stopErr)
	}

	retrieval := EvalMetrics{}
	reranked := EvalMetrics{}

	for _, o := range outcomes {
		report.Results[o.idx] = o.result
		if !o.evaluated {
			report.Skipped++
			continue
		}

		retrieval.Evaluated++
		accumulate(&retrieval, o.relFirst, o.relAt5, o.relNDCG, o.relAP)

		if rerankSvc != nil {
			reranked.Evaluated++
			accumulate(&reranked, o.rerankFirst, o.rerankAt5, o.rerankNDCG, o.rerankAP)
		}
	}

	// A report in which no question could be searched measures nothing.
	if retrieval.Evaluated == 0 && report.Skipped > 0 {
		return nil, fmt.Errorf("No question could be searched: %s", firstError(report.Results))
	}

	finalize(&retrieval)
	report.Retrieval = retrieval
	if rerankSvc != nil {
		finalize(&reranked)
		report.Reranked = &reranked
	}

	return report, nil
}

func evaluateResults(results []*vectorstore.SearchResult, evidence []string) (firstRank, relevantAt5 int, nDCG5, ap float64) {
	rel := make([]int, len(results))
	totalRelevant := 0
	for i, r := range results {
		if isRelevant(r.Content, evidence) {
			rel[i] = 1
			totalRelevant++
			if firstRank == 0 {
				firstRank = i + 1
			}
			if i < 5 {
				relevantAt5++
			}
		}
	}

	var dcg float64
	for i := 0; i < 5 && i < len(rel); i++ {
		if rel[i] == 1 {
			dcg += 1.0 / math.Log2(float64(i+2))
		}
	}
	var idcg float64
	for i := 0; i < 5 && i < totalRelevant; i++ {
		idcg += 1.0 / math.Log2(float64(i+2))
	}
	if idcg > 0 {
		nDCG5 = dcg / idcg
	}

	if totalRelevant > 0 {
		seen := 0
		var sumPrecision float64
		for i := 0; i < len(rel); i++ {
			if rel[i] == 1 {
				seen++
				sumPrecision += float64(seen) / float64(i+1)
			}
		}
		ap = sumPrecision / float64(totalRelevant)
	}

	return firstRank, relevantAt5, nDCG5, ap
}

func accumulate(m *EvalMetrics, firstRank, relevantAt5 int, nDCG, ap float64) {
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
	m.NDCGAt5 += nDCG
	m.MAP += ap
}

func finalize(m *EvalMetrics) {
	if m.Evaluated > 0 {
		m.MRR = m.MRR / float64(m.Evaluated)
		m.PrecisionAt5 = m.PrecisionAt5 / float64(m.Evaluated)
		m.NDCGAt5 = m.NDCGAt5 / float64(m.Evaluated)
		m.MAP = m.MAP / float64(m.Evaluated)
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

// failsEveryQuery reports errors that every other question would hit too.
func failsEveryQuery(err error) bool {
	return errors.Is(err, ErrEmbeddingQuota) || errors.Is(err, ErrEmbeddingKeyRejected) || errors.Is(err, ErrNoEmbeddingKey)
}

func firstError(results []EvalQueryResult) string {
	for _, r := range results {
		if r.Error != "" {
			return r.Error
		}
	}
	return "unknown error"
}
