package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/service/llm"
)

func TestEvalDatasetsLoad(t *testing.T) {
	p, err := evaldata.LoadPlanner()
	if err != nil || len(p.Cases) < 20 || len(p.Catalog) == 0 {
		t.Fatalf("planner dataset: %d cases, %v", len(p.Cases), err)
	}
	titles := map[string]bool{}
	for _, d := range p.Catalog {
		titles[d.Title] = true
	}
	for _, c := range p.Cases {
		if len(c.WantOp) == 0 {
			t.Errorf("%s: no want_op", c.Name)
		}
		for _, list := range [][]string{c.WantDocs, c.DocsWithin, c.Selected, c.Catalog} {
			for _, title := range list {
				if !titles[title] {
					t.Errorf("%s: unknown title %q", c.Name, title)
				}
			}
		}
		for _, h := range c.History {
			for _, title := range h.Cited {
				if !titles[title] {
					t.Errorf("%s: unknown cited title %q", c.Name, title)
				}
			}
		}
	}
	a, err := evaldata.LoadAnswers()
	if err != nil || len(a.Cases) < 10 {
		t.Fatalf("answer dataset: %d cases, %v", len(a.Cases), err)
	}
	for _, c := range a.Cases {
		if len(c.Sources) == 0 || (len(c.Facts) == 0 && !c.Unanswerable) {
			t.Errorf("%s: needs sources and facts (or unanswerable)", c.Name)
		}
	}
}

// evalLLM plans every question as a summary of D1 and answers with a fixed
// text; the judge prompt gets a fixed verdict.
type evalLLM struct {
	mu      sync.Mutex
	verdict string
	answer  string
}

func (f *evalLLM) Chat(_ context.Context, msgs []llm.Message, _ llm.Options) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(msgs[0].Content, "You are grading") {
		return f.verdict, nil
	}
	return `{"operation": "summarize", "documents": ["D1"], "query": "q"}`, nil
}

func (f *evalLLM) ChatStream(context.Context, []llm.Message, llm.Options) (<-chan llm.StreamChunk, error) {
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: f.answer}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

func (f *evalLLM) Provider() llm.Provider { return llm.ProviderOpenAI }

func TestRunPlannerEval_Scores(t *testing.T) {
	data := evaldata.PlannerDataset{
		Catalog: []evaldata.PlannerDoc{{Title: "A.pdf"}, {Title: "B.md"}},
		Cases: []evaldata.PlannerCase{
			{Name: "right", Question: "summarize the doc", WantOp: []string{"summarize"}, WantDocs: []string{"A.pdf"}},
			{Name: "wrong-docs", Question: "summarize the doc", WantOp: []string{"summarize"}, WantDocs: []string{"B.md"}},
			{Name: "gated", Question: "what is x?", WantOp: []string{"lookup"}},
		},
	}
	ctx := llm.WithClients(context.Background(), map[llm.Provider]llm.Client{llm.ProviderOpenAI: &evalLLM{}})
	r := RunPlannerEval(ctx, &config.Config{}, data)
	if r.Cases != 3 || r.ModelCalls != 2 || r.Fallbacks != 0 {
		t.Fatalf("report = %+v", r)
	}
	if !r.Results[0].OpOK || !r.Results[0].DocsOK || r.Results[1].DocsOK || !r.Results[2].OpOK || r.Results[2].Source != "rules" {
		t.Errorf("results = %+v", r.Results)
	}
	if r.BothAccuracy < 0.66 || r.BothAccuracy > 0.67 {
		t.Errorf("both accuracy = %v, want 2/3", r.BothAccuracy)
	}
}

func TestRunPlannerEval_ScoresThePartsOfAQuestion(t *testing.T) {
	const q = "what are the limits and what is the price?"
	data := evaldata.PlannerDataset{
		Catalog: []evaldata.PlannerDoc{{Title: "A.pdf"}, {Title: "B.md"}},
		Cases: []evaldata.PlannerCase{
			{Name: "split", Question: q, WantOp: []string{"lookup"}, WantParts: true},
			{Name: "split-needlessly", Question: q, WantOp: []string{"lookup"}},
		},
	}
	model := &scriptedLLM{}
	reply := `{"operation":"lookup","query":"What are the limits and the price?","searches":["limits","price"]}`
	model.replies = []string{reply, reply}
	ctx := llm.WithClients(context.Background(), map[llm.Provider]llm.Client{llm.ProviderOpenAI: model})
	r := RunPlannerEval(ctx, &config.Config{}, data)
	if !r.Results[0].PartsOK || r.Results[1].PartsOK || r.PartsAccuracy != 0.5 || len(r.Results[0].GotSearches) != 2 {
		t.Fatalf("report = %+v", r)
	}
}

func TestRunAnswerEval_Scores(t *testing.T) {
	cfg := &config.Config{}
	cfg.Prompts.ContextTemplate = "{{.Context}}\nQuestion: {{.Question}}"
	data := evaldata.AnswerDataset{Cases: []evaldata.AnswerCase{{
		Name: "c", Question: "q?", MustCite: []int{2},
		Sources: []evaldata.AnswerSource{{Title: "A", Text: "a"}, {Title: "B", Text: "b"}},
		Facts:   []string{"f1", "f2"},
	}}}
	model := &evalLLM{
		answer:  "It is so [1][3]. Also [1, 2].\n\n:::followups\n- next?",
		verdict: `{"facts": [true, false], "unsupported": ["made up"], "declined": false}`,
	}
	ctx := llm.WithClients(context.Background(), map[llm.Provider]llm.Client{llm.ProviderOpenAI: model})
	r := RunAnswerEval(ctx, cfg, "", data)
	res := r.Results[0]
	if res.Error != "" || strings.Contains(res.Answer, "followups") {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Citations) != 3 || len(res.InvalidCitations) != 1 || res.InvalidCitations[0] != 3 || res.CitationsOK {
		t.Errorf("citations %v invalid %v ok %v", res.Citations, res.InvalidCitations, res.CitationsOK)
	}
	if r.FactRecall != 0.5 || r.Faithfulness != 0 || r.ModelCalls != 2 {
		t.Errorf("report = %+v", r)
	}
}

func TestCitationsIn(t *testing.T) {
	cited, invalid := citationsIn("a [2] b [1, 4] c [2] [x] [0]", 3)
	if fmt.Sprint(cited) != "[0 1 2 4]" || fmt.Sprint(invalid) != "[0 4]" {
		t.Errorf("cited %v invalid %v", cited, invalid)
	}
}

func TestLacksRE(t *testing.T) {
	for _, s := range []string{
		"The provided context does not contain any information regarding the cost.",
		"Who sets up accounts is not specified in the sources.",
		"There is no information about pricing.",
	} {
		if !lacksRE.MatchString(s) {
			t.Errorf("%q should count as saying the sources lack something", s)
		}
	}
	for _, s := range []string{"Kafka is more robust.", "Contact a sales representative for pricing."} {
		if lacksRE.MatchString(s) {
			t.Errorf("%q is a real claim", s)
		}
	}
}
