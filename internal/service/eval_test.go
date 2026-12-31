package service

import (
	"context"
	"math"
	"net/http"
	"reflect"
	"testing"

	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

func passages(texts ...string) []*vectorstore.SearchResult {
	var out []*vectorstore.SearchResult
	for _, t := range texts {
		out = append(out, &vectorstore.SearchResult{Content: t})
	}
	return out
}

func TestEvaluateResults(t *testing.T) {
	owns := evaldata.StringList{"Team B owns y", "Owning team: Team B"}
	for name, tc := range map[string]struct {
		passages []string
		facts    []evaldata.StringList
		want     rankScore
	}{
		"another accepted wording counts": {
			[]string{"noise", "**Owning team:** Team B"}, []evaldata.StringList{owns},
			rankScore{rank: 2, relevantAt5: 1, recall: 1, nDCG: 1 / math.Log2(3), ap: 0.5},
		},
		"found only once every fact is": {
			[]string{"x uses y", "noise", "Team B owns y"}, []evaldata.StringList{{"x uses y"}, owns},
			rankScore{rank: 3, relevantAt5: 2, recall: 1, nDCG: (1 + 0.5) / (1 + 1/math.Log2(3)), ap: (1 + 2.0/3) / 2},
		},
		"half the facts is a miss, with its recall": {
			[]string{"x uses y", "noise"}, []evaldata.StringList{{"x uses y"}, owns},
			rankScore{rank: 0, relevantAt5: 1, recall: 0.5, nDCG: 1 / (1 + 1/math.Log2(3)), ap: 0.5, missing: []string{"Team B owns y"}},
		},
		"one passage can hold them all": {
			[]string{"x uses y. Team B owns y."}, []evaldata.StringList{{"x uses y"}, owns},
			rankScore{rank: 1, relevantAt5: 1, recall: 1, nDCG: 1, ap: 1},
		},
		"a longer name or number is not the fact": {
			[]string{"dispatched from Site TEL-68", "18,350 pallets"}, []evaldata.StringList{{"from Site TEL-6", "8,350 pallets"}},
			rankScore{missing: []string{"from Site TEL-6"}},
		},
		"nothing found": {
			[]string{"noise"}, []evaldata.StringList{owns},
			rankScore{missing: []string{"Team B owns y"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := evaluateResults(passages(tc.passages...), tc.facts)
			for _, v := range []struct {
				name      string
				got, want float64
			}{{"nDCG", got.nDCG, tc.want.nDCG}, {"ap", got.ap, tc.want.ap}, {"recall", got.recall, tc.want.recall}} {
				if math.Abs(v.got-v.want) > 1e-9 {
					t.Errorf("%s = %.4f, want %.4f", v.name, v.got, v.want)
				}
			}
			if got.rank != tc.want.rank || got.relevantAt5 != tc.want.relevantAt5 || !reflect.DeepEqual(got.missing, tc.want.missing) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRunEval_ScoresOnlyQuestionsWithAnAnswerAndByType(t *testing.T) {
	chunks := docChunks("a", 3)
	chunks[0].Content, chunks[1].Content, chunks[2].Content = "x uses y", "Team B owns y", "port 80"
	search := searchOver(t, &fakeIndex{hits: []string{"a-0", "a-1", "a-2"}}, &corpus{windowRepo: windowRepo{chunks: chunks}}, http.StatusOK)
	data := evaldata.Dataset{DefaultKBIDs: []string{"kb"}, Queries: []evaldata.EvalQuery{
		{Query: "port?", QuestionType: "fact", Evidence: []string{"port 80"}},
		{Query: "owner of what x uses?", QuestionType: "multi_hop", Facts: []evaldata.StringList{{"x uses y"}, {"Team B owns y"}}},
		{Query: "lost half", QuestionType: "multi_hop", Facts: []evaldata.StringList{{"x uses y"}, {"gone"}}},
		{Query: "phone number?", QuestionType: "unanswerable"},
		{Query: "no evidence yet"},
	}}

	report, err := RunEval(context.Background(), search, nil, data, 5, nil)
	if err != nil {
		t.Fatal(err)
	}

	m := report.Retrieval
	if m.Evaluated != 3 || report.Unscored != 2 || report.Skipped != 0 {
		t.Fatalf("evaluated %d, unscored %d, skipped %d; want the two without evidence left out", m.Evaluated, report.Unscored, report.Skipped)
	}
	if m.HitAt5 != 2 || math.Abs(m.RecallAt5-(1+1+0.5)/3) > 1e-9 {
		t.Fatalf("hit@5 %d, recall %.3f; want 2 complete and half of the third", m.HitAt5, m.RecallAt5)
	}
	if r := report.Results; !r[3].Unscored || !r[4].Unscored || r[0].Unscored || r[1].FirstRelevantRank != 2 || !reflect.DeepEqual(r[2].Missing, []string{"gone"}) {
		t.Fatalf("results = %+v", r)
	}
	want := []TypeScore{
		{Type: "multi_hop", Questions: 2, Scored: 2, HitAt5: 1, MRR: 0.25},
		{Type: "fact", Questions: 1, Scored: 1, HitAt5: 1, MRR: 1.0 / 3},
		{Type: "unanswerable", Questions: 1},
		{Type: "", Questions: 1},
	}
	if !reflect.DeepEqual(report.ByType, want) {
		t.Fatalf("by type = %+v, want %+v", report.ByType, want)
	}
}

func TestRunEval_NoTypesNoBreakdown(t *testing.T) {
	search := searchOver(t, &fakeIndex{}, &corpus{}, http.StatusOK)
	report, err := RunEval(context.Background(), search, nil, evalDataset(2), 5, nil)
	if err != nil || report.ByType != nil {
		t.Fatalf("by type = %+v, err %v; want none for a dataset without types", report.ByType, err)
	}
}

func TestContainsAny_LineBreakInTableCell(t *testing.T) {
	text := normalizeText("|Black|Two chambers in red, or total power<br>failure|Move stock<br/>out|")
	for _, w := range []string{"total power failure", "move stock out"} {
		if !containsAny(text, []string{w}) {
			t.Errorf("%q not found in a cell that wraps", w)
		}
	}
}
