package service

import (
	"context"
	"strings"
	"unicode"

	"github.com/salman/knowledge-base/internal/evaldata"
)

type EvalQueryResult struct {
	Query             string   `json:"query"`
	Retrieved         int      `json:"retrieved"`
	FirstRelevantRank int      `json:"first_relevant_rank"`
	Relevant          bool     `json:"relevant"`
	Preview           []string `json:"preview,omitempty"`
	Error             string   `json:"error,omitempty"`
}

type EvalReport struct {
	TotalQueries int               `json:"total_queries"`
	Evaluated    int               `json:"evaluated"`
	Skipped      int               `json:"skipped"`
	HitAt1       int               `json:"hit_at_1"`
	HitAt3       int               `json:"hit_at_3"`
	HitAt5       int               `json:"hit_at_5"`
	MRR          float64           `json:"mrr"`
	PrecisionAt5 float64           `json:"precision_at_5"`
	Results      []EvalQueryResult `json:"results"`
}

// RunEval runs the golden dataset through the search service and reports
// retrieval metrics. Relevance is binary: a retrieved chunk is relevant when
// it contains any of the evidence substrings for that query.
func RunEval(
	ctx context.Context,
	searchSvc *SearchService,
	dataset evaldata.Dataset,
	topK int,
	fallbackKBIDs []string,
) (*EvalReport, error) {
	if topK <= 0 {
		topK = 5
	}

	report := &EvalReport{TotalQueries: len(dataset.Queries)}
	var mrrSum float64
	var precisionSum float64

	for _, q := range dataset.Queries {
		kbIDs := q.KnowledgeBaseIDs
		if len(kbIDs) == 0 {
			kbIDs = dataset.DefaultKBIDs
		}
		if len(kbIDs) == 0 {
			kbIDs = fallbackKBIDs
		}
		if len(kbIDs) == 0 {
			report.Skipped++
			report.Results = append(report.Results, EvalQueryResult{
				Query: q.Query,
				Error: "no knowledge base ids configured",
			})
			continue
		}

		result := EvalQueryResult{Query: q.Query}
		results, err := searchSvc.HybridSearch(ctx, q.Query, kbIDs, topK)
		if err != nil {
			result.Error = err.Error()
			report.Skipped++
			report.Results = append(report.Results, result)
			continue
		}

		result.Retrieved = len(results)
		for i, r := range results {
			if i < 3 {
				result.Preview = append(result.Preview, truncate(r.Content, 180))
			}
		}
		relevantAt5 := 0
		for i, r := range results {
			if isRelevant(r.Content, []string(q.Evidence)) {
				result.Relevant = true
				if result.FirstRelevantRank == 0 {
					result.FirstRelevantRank = i + 1
				}
				if i < 5 {
					relevantAt5++
				}
			}
		}

		report.Evaluated++
		if result.FirstRelevantRank > 0 {
			mrrSum += 1.0 / float64(result.FirstRelevantRank)
			if result.FirstRelevantRank <= 1 {
				report.HitAt1++
			}
			if result.FirstRelevantRank <= 3 {
				report.HitAt3++
			}
			if result.FirstRelevantRank <= 5 {
				report.HitAt5++
			}
		}
		precisionSum += float64(relevantAt5) / 5.0
		report.Results = append(report.Results, result)
	}

	if report.Evaluated > 0 {
		report.MRR = mrrSum / float64(report.Evaluated)
		report.PrecisionAt5 = precisionSum / float64(report.Evaluated)
	}

	return report, nil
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
