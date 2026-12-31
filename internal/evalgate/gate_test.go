package evalgate

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/service"
)

const model = "ollama/nomic-embed-text:v1.5@768"

func report(m service.EvalMetrics, ranks map[string]int) service.EvalReport {
	r := service.EvalReport{TotalQueries: m.Evaluated, Retrieval: m}
	for q, rank := range ranks {
		r.Results = append(r.Results, service.EvalQueryResult{Query: q, FirstRelevantRank: rank, Relevant: rank > 0})
	}
	return r
}

func baseMetrics() service.EvalMetrics {
	return service.EvalMetrics{Evaluated: 100, HitAt1: 80, HitAt3: 90, HitAt5: 95, MRR: 0.85, PrecisionAt5: 0.21, NDCGAt5: 0.86, MAP: 0.84}
}

func baseline(t *testing.T) Baseline {
	t.Helper()
	return NewBaseline(report(baseMetrics(), map[string]int{"a": 1, "b": 2, "c": 0, "d": 1}), "golden.json", model, DefaultTolerance(), time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC))
}

func TestCompare_SameScoresPass(t *testing.T) {
	v := Compare(baseline(t), report(baseMetrics(), map[string]int{"a": 1, "b": 2, "c": 0, "d": 1}), model)
	if !v.Pass || v.Problem != "" || len(v.Regressed)+len(v.Improved) != 0 {
		t.Fatalf("identical run should pass cleanly: %+v", v)
	}
}

func TestCompare_SmallDropWithinTolerancePasses(t *testing.T) {
	m := baseMetrics()
	m.MRR -= 0.015
	m.HitAt1 -= 2
	m.HitAt5 -= 1
	if v := Compare(baseline(t), report(m, nil), model); !v.Pass {
		t.Fatalf("drop within tolerance should pass:\n%s", v.Markdown())
	}
}

func TestCompare_EachGatedMetricCanFail(t *testing.T) {
	cases := map[string]func(*service.EvalMetrics){
		"MRR":    func(m *service.EvalMetrics) { m.MRR -= 0.03 },
		"nDCG@5": func(m *service.EvalMetrics) { m.NDCGAt5 -= 0.03 },
		"MAP":    func(m *service.EvalMetrics) { m.MAP -= 0.03 },
		"Hit@1":  func(m *service.EvalMetrics) { m.HitAt1 -= 3 },
		"Hit@5":  func(m *service.EvalMetrics) { m.HitAt5 -= 2 },
	}
	for name, worsen := range cases {
		m := baseMetrics()
		worsen(&m)
		v := Compare(baseline(t), report(m, nil), model)
		if v.Pass {
			t.Errorf("%s: drop beyond tolerance should fail", name)
		}
		for _, r := range v.Rows {
			if r.Name == name && r.Pass {
				t.Errorf("%s: its row should be marked failing", name)
			}
			if r.Name != name && r.Gated && !r.Pass {
				t.Errorf("%s: only %s should fail, but %s did too", name, name, r.Name)
			}
		}
	}
}

func TestCompare_PrecisionIsInformationOnly(t *testing.T) {
	m := baseMetrics()
	m.PrecisionAt5 = 0.05
	if v := Compare(baseline(t), report(m, nil), model); !v.Pass {
		t.Fatal("Precision@5 is shown but not gated")
	}
}

func TestCompare_ImprovementPasses(t *testing.T) {
	m := baseMetrics()
	m.MRR, m.HitAt1 = 0.95, 92
	if v := Compare(baseline(t), report(m, nil), model); !v.Pass {
		t.Fatal("a better run must pass")
	}
}

func TestCompare_NamesQuestionsThatMoved(t *testing.T) {
	v := Compare(baseline(t), report(baseMetrics(), map[string]int{"a": 3, "b": 1, "c": 2, "d": 0, "new": 1}), model)
	got := map[string][2]int{}
	for _, c := range v.Regressed {
		got["worse:"+c.Query] = [2]int{c.Before, c.After}
	}
	for _, c := range v.Improved {
		got["better:"+c.Query] = [2]int{c.Before, c.After}
	}
	want := map[string][2]int{
		"worse:a":  {1, 3},
		"worse:d":  {1, 0}, // fell out of the top 5
		"better:b": {2, 1},
		"better:c": {0, 2}, // newly found
	}
	if len(got) != len(want) {
		t.Fatalf("moved questions = %v, want %v (a question not in the baseline is ignored)", got, want)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %v, want %v", k, got[k], w)
		}
	}
	if v.Regressed[0].Query != "d" {
		t.Errorf("the worst regression (missed) should be listed first, got %q", v.Regressed[0].Query)
	}
}

func TestCompare_OtherEmbeddingModelFails(t *testing.T) {
	v := Compare(baseline(t), report(baseMetrics(), nil), "openai/text-embedding-3-small@1536")
	if v.Pass || !strings.Contains(v.Problem, "embedding model") {
		t.Fatalf("a different embedding model must fail with an explanation: %+v", v)
	}
}

func TestCompare_ErroredQuestionsFail(t *testing.T) {
	r := report(baseMetrics(), nil)
	r.Results = append(r.Results, service.EvalQueryResult{Query: "x", Error: "qdrant down"})
	if v := Compare(baseline(t), r, model); v.Pass || !strings.Contains(v.Problem, "failed to run") {
		t.Fatalf("errored questions must fail the gate: %+v", v)
	}
}

func TestMarkdown_ExplainsFailure(t *testing.T) {
	m := baseMetrics()
	m.MRR -= 0.1
	md := Compare(baseline(t), report(m, map[string]int{"a": 0}), model).Markdown()
	for _, want := range []string{"failed", "| MRR | 0.850 | 0.750 | -0.100 | ❌ below tolerance |", "Questions that got worse (1)", "| a | #1 | missed |", "make eval-baseline"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

func TestBaseline_SaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "baseline.json")
	if _, ok, err := LoadBaseline(path); ok || err != nil {
		t.Fatalf("missing baseline: ok=%v err=%v, want ok=false err=nil", ok, err)
	}
	b := baseline(t)
	if err := b.Save(path); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadBaseline(path)
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if got.Metrics != b.Metrics || got.EmbeddingModel != model || got.Ranks["b"] != 2 || got.Tolerance != DefaultTolerance() || got.UpdatedAt != "2026-12-30" {
		t.Fatalf("round trip lost data: %+v", got)
	}
}

// withContext adds context scores to a report: hits of 100, and the questions
// whose evidence did not reach the context.
func withContext(r service.EvalReport, hits int, missed ...string) service.EvalReport {
	r.Context = &service.ContextMetrics{Evaluated: 100, Hits: hits, HitAt20: 97, HitAt50: 99, AvgChars: 9000, RepeatedShare: 0.1}
	for i := range r.Results {
		r.Results[i].ContextHit = !slices.Contains(missed, r.Results[i].Query)
	}
	return r
}

func contextBaseline() Baseline {
	r := withContext(report(baseMetrics(), map[string]int{"a": 1, "b": 2}), 90, "b")
	return NewBaseline(r, "golden.json", model, DefaultTolerance(), time.Now())
}

func TestCompare_ContextHitIsGated(t *testing.T) {
	ranks := map[string]int{"a": 1, "b": 2}
	if v := Compare(contextBaseline(), withContext(report(baseMetrics(), ranks), 89, "b"), model); !v.Pass {
		t.Fatalf("one question fewer is within tolerance:\n%s", v.Markdown())
	}
	v := Compare(contextBaseline(), withContext(report(baseMetrics(), ranks), 88, "a", "b"), model)
	if v.Pass {
		t.Fatal("losing evidence from the context must fail even when the ranks did not move")
	}
	md := v.Markdown()
	for _, want := range []string{"| Context hit | 90/100 | 88/100 | -2 | ❌ below tolerance |", "| Hit@20 | 97/100 | 97/100 | +0 | info |", "Evidence no longer reaches the answer model (1)", "- a\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

func TestCompare_UnscoredQuestionsAreLeftOut(t *testing.T) {
	r := withContext(report(baseMetrics(), map[string]int{"a": 1, "b": 2}), 90, "b")
	r.Results = append(r.Results, service.EvalQueryResult{Query: "phone number?", Unscored: true})
	b := NewBaseline(r, "golden.json", model, DefaultTolerance(), time.Now())
	if _, ranked := b.Ranks["phone number?"]; ranked || slices.Contains(b.ContextMissed, "phone number?") {
		t.Fatalf("a question without an answer in the documents is not a miss: %+v", b)
	}
	// A baseline from when it still counted as a miss reports no change.
	b.Ranks["phone number?"] = 0
	if v := Compare(b, r, model); !v.Pass || len(v.ContextLost) != 0 || len(v.Regressed) != 0 {
		t.Fatalf("verdict:\n%s", v.Markdown())
	}
}

func TestCompare_TwoPartQuestionsAreGated(t *testing.T) {
	ranks := map[string]int{"a": 1, "b": 2}
	run := func(both int) service.EvalReport {
		r := withContext(report(baseMetrics(), ranks), 90, "b")
		r.Context.TwoPart, r.Context.TwoPartHits, r.Context.TwoPartOneSearch = 12, both, 7
		r.Context.TwoPartMissed = []string{"limits and price?"}
		return r
	}
	b := NewBaseline(run(12), "golden.json", model, DefaultTolerance(), time.Now())
	if v := Compare(b, run(12), model); !v.Pass || !strings.Contains(v.Markdown(), "| Two-part, one search | 7/12 | 7/12 | +0 | info |") {
		t.Fatalf("same score:\n%s", v.Markdown())
	}
	v := Compare(b, run(11), model)
	if md := v.Markdown(); v.Pass || !strings.Contains(md, "| Two-part questions | 12/12 | 11/12 | -1 | ❌ below tolerance |") || !strings.Contains(md, "- limits and price?") {
		t.Fatalf("losing half an answer must fail:\n%s", md)
	}
	// A baseline made before these questions existed has nothing to compare.
	old := contextBaseline()
	if v := Compare(old, run(3), model); !v.Pass || !strings.Contains(v.Markdown(), "| Two-part questions | — | 3/12 |") {
		t.Fatalf("older baseline:\n%s", v.Markdown())
	}
}

func TestCompare_BaselineWithoutContextScoresIsNotGatedOnThem(t *testing.T) {
	v := Compare(baseline(t), withContext(report(baseMetrics(), map[string]int{"a": 1}), 10), model)
	if !v.Pass {
		t.Fatalf("an older baseline has nothing to compare the context with:\n%s", v.Markdown())
	}
	if md := v.Markdown(); !strings.Contains(md, "| Context hit | — | 10/100 |") {
		t.Errorf("the new score must still be shown:\n%s", md)
	}
}
