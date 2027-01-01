package graph

import (
	"fmt"
	"slices"
	"strings"

	"github.com/salman/knowledge-base/internal/evaldata"
)

// Score compares what was found in test documents with the right answers.
type Score struct {
	Documents int `json:"documents"`
	Expected  int `json:"expected"` // facts that must be found
	Found     int `json:"found"`
	Kept      int `json:"kept"` // facts the app kept, optional ones left out
	Correct   int `json:"correct"`
	Dated     int `json:"dated"` // found facts that have dates in the answer
	DatesOK   int `json:"dates_ok"`
}

func (s *Score) Add(o Score) {
	s.Documents += o.Documents
	s.Expected += o.Expected
	s.Found += o.Found
	s.Kept += o.Kept
	s.Correct += o.Correct
	s.Dated += o.Dated
	s.DatesOK += o.DatesOK
}

// Precision is the share of kept facts that are right.
func (s Score) Precision() float64 { return share(s.Correct, s.Kept) }

// Recall is the share of expected facts that were found.
func (s Score) Recall() float64 { return share(s.Found, s.Expected) }

// DateAccuracy is the share of found facts whose dates are right too.
func (s Score) DateAccuracy() float64 { return share(s.DatesOK, s.Dated) }

func share(part, whole int) float64 {
	if whole == 0 {
		return 1
	}
	return float64(part) / float64(whole)
}

// DocScore is the score of one document with what went wrong.
type DocScore struct {
	Score
	Missing  []string `json:"missing,omitempty"`
	Wrong    []string `json:"wrong,omitempty"`
	BadDates []string `json:"bad_dates,omitempty"`
}

// ScoreDoc scores one document's extraction.
func ScoreDoc(s Schema, doc evaldata.GraphDoc, e Extraction) (DocScore, error) {
	out := DocScore{Score: Score{Documents: 1, Expected: len(doc.Facts)}}
	used := make([]bool, len(e.Facts))
	find := func(want evaldata.GraphFact) int {
		best := -1
		for i, f := range e.Facts {
			if used[i] || f.Type != want.Type || !sameForScore(s, e.Entities[f.From], want.From) || !sameForScore(s, e.Entities[f.To], want.To) {
				continue
			}
			if want.Dates != "" && f.Period.same(answerPeriod(want.Dates)) {
				return i
			}
			if best < 0 {
				best = i
			}
		}
		return best
	}
	for _, line := range doc.Facts {
		want, err := evaldata.ParseGraphFact(line)
		if err != nil {
			return out, err
		}
		i := find(want)
		if i < 0 {
			out.Missing = append(out.Missing, line)
			continue
		}
		used[i] = true
		out.Found++
		out.Correct++
		if want.Dates != "" {
			out.Dated++
			if e.Facts[i].Period.same(answerPeriod(want.Dates)) {
				out.DatesOK++
			} else {
				out.BadDates = append(out.BadDates, fmt.Sprintf("%s (got %+v from %q)", line, e.Facts[i].Period, e.Facts[i].Dates))
			}
		}
	}
	optional := 0
	for _, line := range doc.Optional {
		want, err := evaldata.ParseGraphFact(line)
		if err != nil {
			return out, err
		}
		if i := find(want); i >= 0 {
			used[i] = true
			optional++
		}
	}
	for i, f := range e.Facts {
		if !used[i] {
			out.Wrong = append(out.Wrong, fmt.Sprintf("%s | %s | %s", e.Entities[f.From].Name, f.Type, e.Entities[f.To].Name))
		}
	}
	out.Kept = len(e.Facts) - optional
	return out, nil
}

// sameForScore is looser than matching: a few extra words around the
// expected name still count as the right thing.
func sameForScore(s Schema, e Entity, want string) bool {
	t := s.EntityTypes[e.Type]
	a, b := t.nameForms(e.Name), t.nameForms(want)
	if slices.ContainsFunc(a.Names, func(n string) bool { return slices.Contains(b.Names, n) }) {
		return true
	}
	if t.Kind == KindPerson {
		return false
	}
	got, wanted := wordsOf(e.Name), wordsOf(want)
	if len(got) < len(wanted) {
		got, wanted = wanted, got
	}
	return len(wanted) >= 2 && findWords(got, wanted) >= 0
}

// answerPeriod reads the dates of an answer: "2020-01 to 2023-06",
// "2021 to present" or "2025-03".
func answerPeriod(s string) Period {
	start, end, _ := strings.Cut(s, " to ")
	return newPeriod(start, end)
}
