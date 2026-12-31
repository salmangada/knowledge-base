package service

import (
	"context"
	"errors"
	"math"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// gradingLLM answers a question with answers[question] and grades it with
// the verdict and source check stored under the same question.
type gradingLLM struct {
	mu       sync.Mutex
	answers  map[string]string
	verdicts map[string]string
	checks   map[string]string
	streams  int
	chats    int
	err      error
	credits  int // when set, streams after this many fail
}

func lookup(m map[string]string, msgs []llm.Message) string {
	for q, v := range m {
		if strings.Contains(msgs[len(msgs)-1].Content, q) {
			return v
		}
	}
	return ""
}

func (g *gradingLLM) Chat(_ context.Context, msgs []llm.Message, _ llm.Options) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.chats++
	if g.err != nil {
		return "", g.err
	}
	if strings.Contains(msgs[0].Content, "Reference answer:") && !strings.Contains(msgs[0].Content, "Sources:") {
		return lookup(g.verdicts, msgs), nil
	}
	return lookup(g.checks, msgs), nil
}

func (g *gradingLLM) ChatStream(_ context.Context, msgs []llm.Message, _ llm.Options) (<-chan llm.StreamChunk, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.streams++
	if g.err != nil {
		return nil, g.err
	}
	if g.credits > 0 && g.streams > g.credits {
		return nil, errors.New("status code: 429, no credits remaining")
	}
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: lookup(g.answers, msgs) + "\n:::followups\n- more?"}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

func (g *gradingLLM) Provider() llm.Provider { return llm.ProviderOpenAI }

func gradingFixture(t *testing.T, model *gradingLLM) *outcomeFixture {
	f := newOutcomeFixture(t, http.StatusOK)
	f.svc.llmClients = map[llm.Provider]llm.Client{llm.ProviderOpenAI: model}
	f.svc.config.Prompts.ContextTemplate = "{{.Context}}\nQuestion: {{.Question}}"
	return f
}

func emptyReport(d evaldata.Dataset) *EvalReport {
	r := &EvalReport{}
	for _, q := range d.Queries {
		r.Results = append(r.Results, EvalQueryResult{Query: q.Query, Type: q.QuestionType, Unscored: len(q.RequiredFacts()) == 0})
	}
	return r
}

func TestScoreAnswers(t *testing.T) {
	model := &gradingLLM{
		answers: map[string]string{
			"How long are messages kept?": "Seven days [1].",
			"Who owns Kafka?":             "The sources do not say.",
			"How big is it?":              "It keeps ten days [1].",
			"What is the phone number?":   "It is 555 [1].",
		},
		verdicts: map[string]string{
			"How long are messages kept?": `{"verdict":"correct","reason":"same"}`,
			"Who owns Kafka?":             `{"verdict":"missing","reason":"not found"}`,
			"How big is it?":              `{"verdict":"incorrect","reason":"other"}`,
			"What is the phone number?":   `{"verdict":"incorrect","reason":"made up"}`,
		},
		checks: map[string]string{
			"How long are messages kept?": `{"claims":[{"claim":"seven days","supported":true}],"reference_facts":[{"fact":"seven days","in_sources":true}]}`,
			"Who owns Kafka?":             `{"claims":[],"reference_facts":[{"fact":"Team B owns Kafka","in_sources":false}]}`,
			"How big is it?":              `{"claims":[{"claim":"seven","supported":true},{"claim":"ten days","supported":false}],"reference_facts":[{"fact":"seven days","in_sources":true}]}`,
			"What is the phone number?":   `{"claims":[{"claim":"it is 555","supported":false}],"reference_facts":[]}`,
		},
	}
	f := gradingFixture(t, model)
	data := evaldata.Dataset{DefaultKBIDs: []string{"kb1"}, Queries: []evaldata.EvalQuery{
		{Query: "How long are messages kept?", QuestionType: "fact", ExpectedAnswer: "Seven days.", Evidence: []string{"seven days"}},
		{Query: "Who owns Kafka?", QuestionType: "fact", ExpectedAnswer: "Team B.", Evidence: []string{"Team B owns Kafka"}},
		{Query: "How big is it?", QuestionType: "fact", Evidence: []string{"seven days"}}, // graded against its evidence
		{Query: "What is the phone number?", QuestionType: "unanswerable"},
		{Query: "Nothing to grade with"},
	}}
	report := emptyReport(data)

	f.svc.ScoreAnswers(context.Background(), "u1", data, nil, report)

	a := report.Answers
	if a == nil || a.Graded != 4 || a.Failed != 0 || a.Correct != 1 || a.Missing != 1 || a.Incorrect != 2 {
		t.Fatalf("answers = %+v, want 1 correct, 1 missing, 2 incorrect of 4", a)
	}
	if a.Score != -0.25 { // CRAG: (1 + 0 - 1 - 1) / 4
		t.Errorf("score = %v, want -0.25", a.Score)
	}
	if want := (1 + 0.5 + 0) / 3.0; math.Abs(a.Faithfulness-want) > 1e-9 { // the answer without claims is left out
		t.Errorf("faithfulness = %v, want %v", a.Faithfulness, want)
	}
	if want := 2 / 3.0; math.Abs(a.ContextRecall-want) > 1e-9 {
		t.Errorf("context recall = %v, want %v", a.ContextRecall, want)
	}
	if a.SearchFailures != 1 || a.AnswerFailures != 2 || a.Unanswerable != 1 || a.UnanswerableCorrect != 0 {
		t.Errorf("causes = %+v, want 1 search and 2 answer failures", a)
	}
	r := report.Results
	if r[0].Answer.Answer != "Seven days [1]." || r[0].Answer.FailedAt != "" {
		t.Errorf("first = %+v, want the answer without its follow-ups", r[0].Answer)
	}
	if r[1].Answer.FailedAt != FailedAtSearch || !reflect.DeepEqual(r[1].Answer.NotRetrieved, []string{"Team B owns Kafka"}) {
		t.Errorf("second = %+v, want blamed on search", r[1].Answer)
	}
	if r[2].Answer.FailedAt != FailedAtAnswer || !reflect.DeepEqual(r[2].Answer.Unsupported, []string{"ten days"}) {
		t.Errorf("third = %+v, want blamed on the answer", r[2].Answer)
	}
	if r[4].Answer != nil || model.streams != 4 {
		t.Errorf("a question without a reference was asked (%d answers)", model.streams)
	}
	if want := (TypeScore{Type: "fact", Questions: 3, Scored: 3, Graded: 3, Correct: 1, NotFound: 1, Incorrect: 1}); report.ByType[0] != want {
		t.Errorf("by type = %+v, want %+v", report.ByType[0], want)
	}
	if len(f.msgs.saved) != 0 {
		t.Errorf("%d messages saved by an evaluation", len(f.msgs.saved))
	}
}

func TestScoreAnswers_SaysWhichSecondSearchWasMade(t *testing.T) {
	q := "How long are messages kept?"
	model := &gradingLLM{answers: map[string]string{q: ":::check What does Kafka keep? | not stated"}, verdicts: map[string]string{q: `{"verdict":"correct"}`}, checks: map[string]string{q: `{}`}}
	f := gradingFixture(t, model)
	f.svc.config.Conversation.EnableSecondSearch = true
	data := evaldata.Dataset{DefaultKBIDs: []string{"kb1"}, Queries: []evaldata.EvalQuery{{Query: q, ExpectedAnswer: "Seven days."}}}
	report := emptyReport(data)

	f.svc.ScoreAnswers(context.Background(), "u1", data, nil, report)

	if g := report.Results[0].Answer; g == nil || g.SecondSearch != "What does Kafka keep?" || model.streams != 2 {
		t.Fatalf("grade = %+v after %d answers", g, model.streams)
	}
	if report.Answers.SecondSearches != 1 {
		t.Fatalf("second searches = %d, want 1", report.Answers.SecondSearches)
	}
}

func TestScoreAnswers_SaysWhatTheModelLookedUp(t *testing.T) {
	f, model, _ := toolChat(t, looksUp(ownerQuery, "Where is Team Heron?"), says("Team Heron [2]."))
	model.scriptedLLM.replies = []string{`{"verdict":"correct"}`, `{}`}
	data := evaldata.Dataset{DefaultKBIDs: []string{"kb1"}, Queries: []evaldata.EvalQuery{{Query: siteQuestion, ExpectedAnswer: "Team Heron."}}}
	report := emptyReport(data)

	f.svc.ScoreAnswers(context.Background(), "u1", data, nil, report)

	if g := report.Results[0].Answer; g == nil || g.Verdict != VerdictCorrect || g.SecondSearch != ownerQuery+"; Where is Team Heron?" {
		t.Fatalf("grade = %+v", g)
	}
	if report.Answers.SecondSearches != 1 {
		t.Fatalf("answers with a second search = %d, want 1", report.Answers.SecondSearches)
	}
}

func TestScoreAnswers_StopsWhenEveryCallFails(t *testing.T) {
	model := &gradingLLM{err: errors.New("status code: 401")}
	f := gradingFixture(t, model)
	data := evalDataset(100)
	data.DefaultKBIDs = []string{"kb1"}
	report := emptyReport(data)

	f.svc.ScoreAnswers(context.Background(), "u1", data, nil, report)

	if a := report.Answers; a == nil || a.Graded != 0 || !strings.Contains(a.Error, "401") {
		t.Fatalf("answers = %+v, want the reason nothing was graded", a)
	}
	if model.streams > 12 {
		t.Fatalf("%d model calls although every one fails", model.streams)
	}
}

func TestScoreAnswers_StopsWhenTheCreditsRunOut(t *testing.T) {
	model := &gradingLLM{credits: 20, answers: map[string]string{"": "Yes."}, verdicts: map[string]string{"": `{"verdict":"correct"}`}, checks: map[string]string{"": `{}`}}
	f := gradingFixture(t, model)
	data := evalDataset(100)
	data.DefaultKBIDs = []string{"kb1"}
	for i := range data.Queries {
		data.Queries[i].ExpectedAnswer = "Yes."
	}
	report := emptyReport(data)

	f.svc.ScoreAnswers(context.Background(), "u1", data, nil, report)

	a := report.Answers
	if a.Graded != 20 || a.Failed != 80 || !strings.Contains(a.Error, "no credits") {
		t.Fatalf("answers = %+v, want 20 graded, 80 not, and the reason", a)
	}
	if model.streams > 32 {
		t.Fatalf("asked %d questions, want it to stop soon after the 20th", model.streams)
	}
}

func TestScoreAnswers_UnreadableGradeIsAFailureNotAMiss(t *testing.T) {
	q := "How long are messages kept?"
	model := &gradingLLM{answers: map[string]string{q: "Seven days [1]."}, verdicts: map[string]string{q: `{"verdict":"great"}`}}
	f := gradingFixture(t, model)
	data := evaldata.Dataset{DefaultKBIDs: []string{"kb1"}, Queries: []evaldata.EvalQuery{{Query: q, ExpectedAnswer: "Seven days."}}}
	report := emptyReport(data)

	f.svc.ScoreAnswers(context.Background(), "u1", data, nil, report)

	if a := report.Answers; a.Graded != 0 || a.Failed != 1 || a.Missing != 0 || report.Results[0].Answer.Error == "" {
		t.Fatalf("answers = %+v, first = %+v", a, report.Results[0].Answer)
	}
}
