package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// EvalMetrics holds aggregate retrieval metrics for a single pipeline stage. A
// question is found at the rank where the passages first hold all its facts.
type EvalMetrics struct {
	Evaluated    int     `json:"evaluated"`
	HitAt1       int     `json:"hit_at_1"`
	HitAt3       int     `json:"hit_at_3"`
	HitAt5       int     `json:"hit_at_5"`
	MRR          float64 `json:"mrr"`
	PrecisionAt5 float64 `json:"precision_at_5"`
	NDCGAt5      float64 `json:"ndcg_at_5"`
	MAP          float64 `json:"map"`
	// RecallAt5 is the average share of a question's facts in the top 5.
	RecallAt5 float64 `json:"recall_at_5"`
}

type EvalQueryResult struct {
	Query                     string       `json:"query"`
	Type                      string       `json:"type,omitempty"`
	Unscored                  bool         `json:"unscored,omitempty"` // no evidence to look for
	Retrieved                 int          `json:"retrieved"`
	FirstRelevantRank         int          `json:"first_relevant_rank"`
	RerankedFirstRelevantRank int          `json:"reranked_first_relevant_rank,omitempty"`
	Relevant                  bool         `json:"relevant"`
	Missing                   []string     `json:"missing,omitempty"`     // facts not in the top 5
	ContextHit                bool         `json:"context_hit,omitempty"` // set by ScoreContext
	Preview                   []string     `json:"preview,omitempty"`
	Answer                    *AnswerGrade `json:"answer,omitempty"` // set by ScoreAnswers
	Error                     string       `json:"error,omitempty"`
}

// EvalReport contains side-by-side metrics for the retrieval stage (before
// reranking) and, when a reranker is available, the reranked stage.
type EvalReport struct {
	TotalQueries int               `json:"total_queries"`
	Skipped      int               `json:"skipped"`
	Unscored     int               `json:"unscored,omitempty"` // left out of the search metrics
	Retrieval    EvalMetrics       `json:"retrieval"`
	Reranked     *EvalMetrics      `json:"reranked,omitempty"`
	Context      *ContextMetrics   `json:"context,omitempty"` // set by ScoreContext
	Answers      *AnswerMetrics    `json:"answers,omitempty"` // set by ScoreAnswers
	ByType       []TypeScore       `json:"by_type,omitempty"`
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
		idx       int
		result    EvalQueryResult
		searched  bool
		retrieval rankScore
		reranked  rankScore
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
			o := outcome{idx: idx, result: EvalQueryResult{Query: q.Query, Type: q.QuestionType}}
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

			o.searched = true
			facts := q.RequiredFacts()
			if len(facts) == 0 {
				o.result.Unscored = true
				outcomes[idx] = o
				return
			}

			o.retrieval = evaluateResults(results[:min(topK, len(results))], facts)
			o.result.FirstRelevantRank = o.retrieval.rank
			o.result.Relevant = o.retrieval.rank > 0
			o.result.Missing = o.retrieval.missing

			if rerankSvc != nil && len(results) > 0 {
				reranked, rerankErr := rerankSvc.RerankCrossEncoderOnly(ctx, q.Query, results)
				if rerankErr != nil || len(reranked) == 0 {
					// Scored as unchanged rather than as a miss.
					reranked = results
				}
				o.reranked = evaluateResults(reranked[:min(topK, len(reranked))], facts)
				o.result.RerankedFirstRelevantRank = o.reranked.rank
			}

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
		if !o.searched {
			report.Skipped++
			continue
		}
		if o.result.Unscored {
			report.Unscored++
			continue
		}

		accumulate(&retrieval, o.retrieval)
		if rerankSvc != nil {
			accumulate(&reranked, o.reranked)
		}
	}

	// A report in which no question could be searched measures nothing.
	if report.Skipped > 0 && report.Skipped == len(outcomes) {
		return nil, fmt.Errorf("No question could be searched: %s", firstError(report.Results))
	}

	finalize(&retrieval)
	report.Retrieval = retrieval
	if rerankSvc != nil {
		finalize(&reranked)
		report.Reranked = &reranked
	}
	report.scoreTypes()

	return report, nil
}

// rankScore is how one question did in a ranked list of passages.
type rankScore struct {
	rank        int // where the last missing fact was found; 0 = not all were
	relevantAt5 int
	recall      float64 // share of the facts found
	nDCG, ap    float64
	missing     []string // the facts not found, in their first wording
}

// evaluateResults scores results for a question that needs every one of
// facts. A passage is relevant when it holds any of them; a fact no passage
// holds counts as one relevant passage that was not retrieved.
func evaluateResults(results []*vectorstore.SearchResult, facts []evaldata.StringList) rankScore {
	var s rankScore
	found := make([]bool, len(facts))
	left := len(facts)
	relevant := 0
	var dcg, sumPrecision float64
	for i, r := range results {
		hit := false
		text := normalizeText(r.Content)
		for f, wordings := range facts {
			if !containsAny(text, wordings) {
				continue
			}
			hit = true
			if !found[f] {
				found[f] = true
				if left--; left == 0 {
					s.rank = i + 1
				}
			}
		}
		if !hit {
			continue
		}
		relevant++
		sumPrecision += float64(relevant) / float64(i+1)
		if i < 5 {
			s.relevantAt5++
			dcg += 1 / math.Log2(float64(i+2))
		}
	}
	for f, ok := range found {
		if !ok {
			s.missing = append(s.missing, facts[f][0])
		}
	}

	ideal := relevant + left
	var idcg float64
	for i := range min(5, ideal) {
		idcg += 1 / math.Log2(float64(i+2))
	}
	if ideal > 0 {
		s.nDCG, s.ap = dcg/idcg, sumPrecision/float64(ideal)
	}
	if len(facts) > 0 {
		s.recall = 1 - float64(left)/float64(len(facts))
	}
	return s
}

func accumulate(m *EvalMetrics, s rankScore) {
	m.Evaluated++
	if s.rank > 0 {
		m.MRR += 1.0 / float64(s.rank)
		if s.rank <= 1 {
			m.HitAt1++
		}
		if s.rank <= 3 {
			m.HitAt3++
		}
		if s.rank <= 5 {
			m.HitAt5++
		}
	}
	m.PrecisionAt5 += float64(s.relevantAt5) / 5.0
	m.NDCGAt5 += s.nDCG
	m.MAP += s.ap
	m.RecallAt5 += s.recall
}

func finalize(m *EvalMetrics) {
	if m.Evaluated > 0 {
		m.MRR = m.MRR / float64(m.Evaluated)
		m.PrecisionAt5 = m.PrecisionAt5 / float64(m.Evaluated)
		m.NDCGAt5 = m.NDCGAt5 / float64(m.Evaluated)
		m.MAP = m.MAP / float64(m.Evaluated)
		m.RecallAt5 = m.RecallAt5 / float64(m.Evaluated)
	}
}

// TypeScore is one question type's part of a report.
type TypeScore struct {
	Type      string  `json:"type"`
	Questions int     `json:"questions"`
	Scored    int     `json:"scored"` // by search
	HitAt5    int     `json:"hit_at_5"`
	MRR       float64 `json:"mrr"`
	// ContextHits counts the questions with every fact in the chat's context.
	ContextHits int `json:"context_hits,omitempty"`
	// The chat's graded answers, when the run had them.
	Graded    int `json:"graded,omitempty"`
	Correct   int `json:"correct,omitempty"`
	NotFound  int `json:"not_found,omitempty"`
	Incorrect int `json:"incorrect,omitempty"`
}

// scoreTypes fills ByType from the results, most questions first. A dataset
// without question types gets no breakdown.
func (r *EvalReport) scoreTypes() {
	r.ByType = nil
	at := map[string]int{}
	var types []TypeScore
	for _, res := range r.Results {
		i, seen := at[res.Type]
		if !seen {
			i = len(types)
			at[res.Type] = i
			types = append(types, TypeScore{Type: res.Type})
		}
		t := &types[i]
		t.Questions++
		if a := res.Answer; a != nil && a.Error == "" {
			t.Graded++
			switch a.Verdict {
			case VerdictCorrect:
				t.Correct++
			case VerdictMissing:
				t.NotFound++
			default:
				t.Incorrect++
			}
		}
		if res.Unscored || res.Error != "" {
			continue
		}
		t.Scored++
		rank := res.FirstRelevantRank
		if r.Reranked != nil {
			rank = res.RerankedFirstRelevantRank
		}
		if rank > 0 {
			t.HitAt5++
			t.MRR += 1 / float64(rank)
		}
		if res.ContextHit {
			t.ContextHits++
		}
	}
	if _, untyped := at[""]; untyped && len(types) == 1 {
		return
	}
	for i := range types {
		if types[i].Scored > 0 {
			types[i].MRR /= float64(types[i].Scored)
		}
	}
	sort.SliceStable(types, func(i, j int) bool { return types[i].Questions > types[j].Questions })
	r.ByType = types
}

func isRelevant(content string, evidence []string) bool {
	return containsAny(normalizeText(content), evidence)
}

// containsAny reports whether normalized text contains one of wordings, as
// whole words: "Site A-1" is not in "Site A-12".
func containsAny(text string, wordings []string) bool {
	text = " " + text + " "
	for _, w := range wordings {
		if n := normalizeText(w); n != "" && strings.Contains(text, " "+n+" ") {
			return true
		}
	}
	return false
}

// lineBreaks are the breaks of wrapped table cells: "total power<br>failure".
var lineBreaks = strings.NewReplacer("<br>", " ", "<br/>", " ", "<br />", " ")

// normalizeText lowercases, strips punctuation, and collapses whitespace so
// evidence matches tolerate formatting differences like "2020 - 2022" vs
// "2020-2022".
func normalizeText(s string) string {
	s = lineBreaks.Replace(strings.ToLower(s))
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
