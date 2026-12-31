// Package evalgate compares a retrieval evaluation with a committed baseline,
// so CI can fail a change that makes search worse. The numbers come from
// service.RunEval; this package only decides pass or fail and explains why.
package evalgate

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/salman/knowledge-base/internal/service"
)

// Tolerance is how far a metric may fall below the baseline before the gate
// fails. Scores are absolute (0.02 MRR), hits are a number of questions.
type Tolerance struct {
	MRR     float64 `json:"mrr"`
	NDCGAt5 float64 `json:"ndcg_at_5"`
	MAP     float64 `json:"map"`
	HitAt1  int     `json:"hit_at_1"`
	HitAt5  int     `json:"hit_at_5"`
	// ContextHits is for questions whose evidence reaches the answer model.
	ContextHits int `json:"context_hits"`
	// TwoPart is for two-part questions with evidence for both parts.
	TwoPart int `json:"two_part"`
}

// DefaultTolerance absorbs tiny run-to-run noise. On 100 questions, one
// question moving from rank 1 to rank 2 costs about 0.005 MRR.
func DefaultTolerance() Tolerance {
	return Tolerance{MRR: 0.02, NDCGAt5: 0.02, MAP: 0.02, HitAt1: 2, HitAt5: 1, ContextHits: 1}
}

// Baseline is the committed result the gate compares against.
type Baseline struct {
	Dataset        string              `json:"dataset"`
	EmbeddingModel string              `json:"embedding_model"`
	UpdatedAt      string              `json:"updated_at"`
	Tolerance      Tolerance           `json:"tolerance"`
	Metrics        service.EvalMetrics `json:"metrics"`
	// Ranks maps each question to the rank of its first relevant passage
	// (0 = not in the top 5), so a failure can name the questions that moved.
	Ranks map[string]int `json:"ranks"`
	// Context is nil in baselines made before the context was scored.
	Context *service.ContextMetrics `json:"context,omitempty"`
	// ContextMissed lists the questions whose evidence did not reach the
	// answer model.
	ContextMissed []string `json:"context_missed,omitempty"`
}

// NewBaseline records report as the new baseline. An existing tolerance is
// kept, so tuning it by hand survives a baseline update.
func NewBaseline(report service.EvalReport, dataset, model string, tol Tolerance, now time.Time) Baseline {
	b := Baseline{
		Dataset:        dataset,
		EmbeddingModel: model,
		UpdatedAt:      now.UTC().Format("2006-01-02"),
		Tolerance:      tol,
		Metrics:        report.Retrieval,
		Ranks:          make(map[string]int, len(report.Results)),
		Context:        report.Context,
	}
	for _, r := range report.Results {
		if r.Error == "" && !r.Unscored {
			b.Ranks[r.Query] = r.FirstRelevantRank
			if report.Context != nil && !r.ContextHit {
				b.ContextMissed = append(b.ContextMissed, r.Query)
			}
		}
	}
	sort.Strings(b.ContextMissed)
	return b
}

// LoadBaseline reads a baseline file. A missing file is not an error: it
// returns ok=false so the caller can ask for `make eval-baseline`.
func LoadBaseline(path string) (b Baseline, ok bool, err error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return b, false, nil
	}
	if err != nil {
		return b, false, err
	}
	if err := json.Unmarshal(data, &b); err != nil {
		return b, false, fmt.Errorf("%s: %w", path, err)
	}
	return b, true, nil
}

// Save writes the baseline as indented JSON with sorted keys, so updates
// produce readable diffs in a pull request.
func (b Baseline) Save(path string) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// MetricRow is one line of the comparison table.
type MetricRow struct {
	Name     string
	Baseline string
	Current  string
	Change   string
	Gated    bool
	Pass     bool
}

// QueryChange is a question whose rank moved.
type QueryChange struct {
	Query  string
	Before int // 0 = not in the top 5
	After  int
}

// Verdict is the gate's decision with everything needed to explain it.
type Verdict struct {
	Pass bool
	// Problem is set when the run can't be compared at all (another
	// embedding model, or questions that errored).
	Problem   string
	Evaluated int
	Rows      []MetricRow
	Regressed []QueryChange
	Improved  []QueryChange
	// ContextLost are questions whose evidence reached the answer model in
	// the baseline and no longer does.
	ContextLost []string
}

// Compare decides whether report is good enough against baseline b.
func Compare(b Baseline, report service.EvalReport, model string) Verdict {
	cur, base, tol := report.Retrieval, b.Metrics, b.Tolerance
	v := Verdict{Pass: true, Evaluated: cur.Evaluated}

	if b.EmbeddingModel != "" && model != b.EmbeddingModel {
		v.Pass = false
		v.Problem = fmt.Sprintf("The baseline was made with embedding model %q, but this run used %q. Scores from different models can't be compared; run `make eval-baseline` with the model CI uses.", b.EmbeddingModel, model)
	}
	var errored int
	for _, r := range report.Results {
		if r.Error != "" {
			errored++
		}
	}
	if errored > 0 && v.Problem == "" {
		v.Pass = false
		v.Problem = fmt.Sprintf("%d question(s) failed to run (see the log), so the scores are incomplete.", errored)
	}

	score := func(name string, before, after, allowed float64) {
		ok := after >= before-allowed-1e-9
		v.Rows = append(v.Rows, MetricRow{
			Name: name, Baseline: fmt.Sprintf("%.3f", before), Current: fmt.Sprintf("%.3f", after),
			Change: signed(after - before), Gated: true, Pass: ok,
		})
		v.Pass = v.Pass && ok
	}
	hits := func(name string, before, after, allowed int) {
		ok := after >= before-allowed
		v.Rows = append(v.Rows, MetricRow{
			Name:     name,
			Baseline: fmt.Sprintf("%d/%d", before, base.Evaluated),
			Current:  fmt.Sprintf("%d/%d", after, cur.Evaluated),
			Change:   fmt.Sprintf("%+d", after-before), Gated: true, Pass: ok,
		})
		v.Pass = v.Pass && ok
	}
	score("MRR", base.MRR, cur.MRR, tol.MRR)
	score("nDCG@5", base.NDCGAt5, cur.NDCGAt5, tol.NDCGAt5)
	score("MAP", base.MAP, cur.MAP, tol.MAP)
	hits("Hit@1", base.HitAt1, cur.HitAt1, tol.HitAt1)
	hits("Hit@5", base.HitAt5, cur.HitAt5, tol.HitAt5)
	info := func(name string, before, after float64) {
		v.Rows = append(v.Rows, MetricRow{Name: name, Baseline: fmt.Sprintf("%.3f", before), Current: fmt.Sprintf("%.3f", after), Change: signed(after - before), Pass: true})
	}
	info("Precision@5", base.PrecisionAt5, cur.PrecisionAt5)
	info("Recall@5", base.RecallAt5, cur.RecallAt5)
	v.compareContext(b, report)

	for _, r := range report.Results {
		before, known := b.Ranks[r.Query]
		if !known || r.Error != "" || r.Unscored || before == r.FirstRelevantRank {
			continue
		}
		c := QueryChange{Query: r.Query, Before: before, After: r.FirstRelevantRank}
		if worse(before, r.FirstRelevantRank) {
			v.Regressed = append(v.Regressed, c)
		} else {
			v.Improved = append(v.Improved, c)
		}
	}
	sort.SliceStable(v.Regressed, func(i, j int) bool { return rankKey(v.Regressed[i].After) > rankKey(v.Regressed[j].After) })
	return v
}

// compareContext adds the context scores. Only the hits are gated, and only
// when the baseline has them.
func (v *Verdict) compareContext(b Baseline, report service.EvalReport) {
	cur, base := report.Context, b.Context
	if cur == nil {
		return
	}
	row := func(name, before, after, change string) *MetricRow {
		if base == nil {
			before, change = "—", ""
		}
		v.Rows = append(v.Rows, MetricRow{Name: name, Baseline: before, Current: after, Change: change, Pass: true})
		return &v.Rows[len(v.Rows)-1]
	}
	old := service.ContextMetrics{}
	if base != nil {
		old = *base
	}
	hits := func(name string, before, after int) *MetricRow {
		return row(name, fmt.Sprintf("%d/%d", before, old.Evaluated), fmt.Sprintf("%d/%d", after, cur.Evaluated), fmt.Sprintf("%+d", after-before))
	}

	gated := hits("Context hit", old.Hits, cur.Hits)
	if base != nil {
		gated.Gated = true
		gated.Pass = cur.Hits >= old.Hits-b.Tolerance.ContextHits
		v.Pass = v.Pass && gated.Pass
	}
	if cur.TwoPart > 0 {
		v.compareTwoPart(old, *cur, b.Tolerance.TwoPart)
	}
	hits("Hit@20", old.HitAt20, cur.HitAt20)
	hits("Hit@50", old.HitAt50, cur.HitAt50)
	row("Context size (chars)", fmt.Sprint(old.AvgChars), fmt.Sprint(cur.AvgChars), fmt.Sprintf("%+d", cur.AvgChars-old.AvgChars))
	row("Repeated text", fmt.Sprintf("%.1f%%", 100*old.RepeatedShare), fmt.Sprintf("%.1f%%", 100*cur.RepeatedShare), fmt.Sprintf("%+.1f%%", 100*(cur.RepeatedShare-old.RepeatedShare)))

	if base == nil {
		return
	}
	missed := make(map[string]bool, len(b.ContextMissed))
	for _, q := range b.ContextMissed {
		missed[q] = true
	}
	for _, r := range report.Results {
		if _, known := b.Ranks[r.Query]; known && r.Error == "" && !r.Unscored && !r.ContextHit && !missed[r.Query] {
			v.ContextLost = append(v.ContextLost, r.Query)
		}
	}
}

// compareTwoPart adds the questions that need evidence for two things. They
// are gated once the baseline has them.
func (v *Verdict) compareTwoPart(old, cur service.ContextMetrics, allowed int) {
	row := func(name string, before, after int) MetricRow {
		r := MetricRow{Name: name, Baseline: "—", Current: fmt.Sprintf("%d/%d", after, cur.TwoPart), Pass: true}
		if old.TwoPart > 0 {
			r.Baseline, r.Change = fmt.Sprintf("%d/%d", before, old.TwoPart), fmt.Sprintf("%+d", after-before)
		}
		return r
	}
	gated := row("Two-part questions", old.TwoPartHits, cur.TwoPartHits)
	if old.TwoPart > 0 {
		gated.Gated = true
		gated.Pass = cur.TwoPartHits >= old.TwoPartHits-allowed
		v.Pass = v.Pass && gated.Pass
		if !gated.Pass {
			v.ContextLost = append(v.ContextLost, cur.TwoPartMissed...)
		}
	}
	v.Rows = append(v.Rows, gated, row("Two-part, one search", old.TwoPartOneSearch, cur.TwoPartOneSearch))
}

// worse reports whether a question ranked worse after than before (0 means
// it fell out of the top 5, the worst outcome).
func worse(before, after int) bool { return rankKey(after) > rankKey(before) }

func rankKey(rank int) int {
	if rank <= 0 {
		return 1 << 20
	}
	return rank
}

func signed(d float64) string {
	if d > -0.0005 && d < 0.0005 {
		return "0.000"
	}
	return fmt.Sprintf("%+.3f", d)
}

func rankText(rank int) string {
	if rank <= 0 {
		return "missed"
	}
	return fmt.Sprintf("#%d", rank)
}

// Markdown renders the verdict for the CI run summary and the log.
func (v Verdict) Markdown() string {
	var sb strings.Builder
	if v.Pass {
		fmt.Fprintf(&sb, "### ✅ Retrieval eval gate passed\n\n")
	} else {
		fmt.Fprintf(&sb, "### ❌ Retrieval eval gate failed\n\n")
	}
	if v.Problem != "" {
		fmt.Fprintf(&sb, "%s\n\n", v.Problem)
	}
	fmt.Fprintf(&sb, "%d questions evaluated.\n\n", v.Evaluated)
	sb.WriteString("| Metric | Baseline | This change | Difference | |\n|---|---|---|---|---|\n")
	for _, r := range v.Rows {
		mark := "info"
		if r.Gated {
			mark = "✅"
			if !r.Pass {
				mark = "❌ below tolerance"
			}
		}
		fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s |\n", r.Name, r.Baseline, r.Current, r.Change, mark)
	}
	writeChanges := func(title string, changes []QueryChange) {
		if len(changes) == 0 {
			return
		}
		fmt.Fprintf(&sb, "\n**%s (%d)**\n\n| Question | Before | After |\n|---|---|---|\n", title, len(changes))
		for i, c := range changes {
			if i == 25 {
				fmt.Fprintf(&sb, "| … and %d more | | |\n", len(changes)-25)
				break
			}
			fmt.Fprintf(&sb, "| %s | %s | %s |\n", strings.ReplaceAll(c.Query, "|", "\\|"), rankText(c.Before), rankText(c.After))
		}
	}
	writeChanges("Questions that got worse", v.Regressed)
	writeChanges("Questions that got better", v.Improved)
	if len(v.ContextLost) > 0 {
		fmt.Fprintf(&sb, "\n**Evidence no longer reaches the answer model (%d)**\n\n", len(v.ContextLost))
		for _, q := range v.ContextLost {
			fmt.Fprintf(&sb, "- %s\n", q)
		}
	}
	if !v.Pass {
		sb.WriteString("\nIf the drop is intended (for example a deliberate trade-off), run `make eval-baseline`, commit `internal/evaldata/gate/baseline.json`, and explain the change in the pull request.\n")
	}
	return sb.String()
}
