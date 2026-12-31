package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// The answer score follows two open standards. CRAG (arXiv 2406.04744) grades
// the answer: correct 1, missing 0, incorrect -1. RAGAS defines faithfulness
// (claims the sources support / all claims) and context recall (reference
// facts the sources state / all reference facts).

// Verdicts of an answer, compared with the reference answer.
const (
	VerdictCorrect   = "correct"
	VerdictMissing   = "missing"
	VerdictIncorrect = "incorrect"
)

// Where a wrong or missing answer went wrong: the passages lacked a fact, or
// they had everything and the answer did not use it.
const (
	FailedAtSearch = "search"
	FailedAtAnswer = "answer"
)

// AnswerGrade is the chat's answer to one golden question and its grades.
type AnswerGrade struct {
	Answer        string   `json:"answer"`
	Verdict       string   `json:"verdict,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	Faithfulness  *float64 `json:"faithfulness,omitempty"` // nil when the answer claims nothing
	Unsupported   []string `json:"unsupported,omitempty"`
	ContextRecall *float64 `json:"context_recall,omitempty"`
	NotRetrieved  []string `json:"not_retrieved,omitempty"` // reference facts the passages lack
	FailedAt      string   `json:"failed_at,omitempty"`
	SecondSearch  string   `json:"second_search,omitempty"` // what the model searched for again, joined by "; "
	Error         string   `json:"error,omitempty"`         // not graded
}

// AnswerMetrics sums up the graded answers.
type AnswerMetrics struct {
	Graded    int `json:"graded"`
	Failed    int `json:"failed,omitempty"` // not asked, answered or graded
	Correct   int `json:"correct"`
	Missing   int `json:"missing"`
	Incorrect int `json:"incorrect"`
	// Score is the CRAG score, -1 to 1.
	Score         float64 `json:"score"`
	Faithfulness  float64 `json:"faithfulness"`
	ContextRecall float64 `json:"context_recall"`
	// SearchFailures and AnswerFailures split the answers that are not correct.
	SearchFailures int `json:"search_failures"`
	AnswerFailures int `json:"answer_failures"`
	// SecondSearches counts the answers that needed another search.
	SecondSearches int `json:"second_searches,omitempty"`
	// Unanswerable questions are correct when the chat says it has no answer.
	Unanswerable        int    `json:"unanswerable,omitempty"`
	UnanswerableCorrect int    `json:"unanswerable_correct,omitempty"`
	Error               string `json:"error,omitempty"` // the first failure
}

const (
	gradeConcurrency = 4
	gradeTimeout     = 3 * time.Minute
	// maxFailedInRow stops the grading: the key, the credits or the model is
	// the problem, not the question.
	maxFailedInRow = 5
)

const verdictPrompt = `You grade an assistant's answer against a reference answer written by a person.

Question: {{.Question}}

Reference answer: {{.Reference}}

Assistant's answer:
"""
{{.Answer}}
"""

Choose one verdict:
- "correct": it states every main fact of the reference that the question asks for, in any wording. Extra details are fine unless they contradict the reference.
- "missing": it says it could not find the answer, or a needed part of it, and states nothing that contradicts the reference.
- "incorrect": it contradicts the reference, or gives something else as the answer.
When the reference says the documents do not have the answer, "correct" is an answer that says so (or says it found nothing about the exact thing asked), and "incorrect" is one that answers anyway.

Reply with JSON only: {"verdict": "...", "reason": "one short sentence"}`

const sourceCheckPrompt = `You check an assistant's answer against the sources it was given.

Sources:
{{.Sources}}

Question: {{.Question}}

Reference answer: {{.Reference}}

Assistant's answer:
"""
{{.Answer}}
"""

1. "claims": split the assistant's answer into its separate factual claims, at most 12. For each, "supported" is true when the sources state it, in any wording. It must be about the same thing: a source about "Pump A-12" does not support a claim about "Pump A-1". Leave out headings, offers of help and statements that the sources lack something.
2. "reference_facts": split the reference answer into its facts, at most 6. For each, "in_sources" is true when the sources state it.

Reply with JSON only:
{"claims": [{"claim": "...", "supported": true}], "reference_facts": [{"fact": "...", "in_sources": true}]}`

const noAnswerReference = "The documents do not have the answer to this question."

// ScoreAnswers asks the chat every question that has a reference answer (or
// is known to have none), as userID, and adds the graded answers to report.
// Nothing is saved. It makes three model calls per question, four when the
// chat searches twice.
func (s *ChatService) ScoreAnswers(ctx context.Context, userID string, dataset evaldata.Dataset, fallbackKBIDs []string, report *EvalReport) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var m AnswerMetrics
	var mu sync.Mutex
	failedInRow := 0
	count := func(g *AnswerGrade) {
		mu.Lock()
		defer mu.Unlock()
		if g.Error == "" {
			failedInRow = 0
			return
		}
		if m.Error == "" {
			m.Error = g.Error
		}
		if failedInRow++; failedInRow >= maxFailedInRow {
			cancel()
		}
	}

	grades := make([]*AnswerGrade, len(report.Results))
	sem := make(chan struct{}, gradeConcurrency)
	var wg sync.WaitGroup
	for i, q := range dataset.Queries {
		if i >= len(grades) || !q.NoAnswer() && q.Reference() == "" {
			continue
		}
		sem <- struct{}{}
		if ctx.Err() != nil {
			<-sem
			m.Failed++ // not asked
			continue
		}
		wg.Go(func() {
			defer func() { <-sem }()
			qctx, done := context.WithTimeout(ctx, gradeTimeout)
			defer done()
			grades[i] = s.gradeAnswer(qctx, userID, q, evalKBIDs(q, dataset, fallbackKBIDs))
			count(grades[i])
		})
	}
	wg.Wait()

	var claimed, recalled int
	for i, g := range grades {
		if g == nil {
			continue
		}
		report.Results[i].Answer = g
		if g.Error != "" {
			m.Failed++
			continue
		}
		m.Graded++
		if g.SecondSearch != "" {
			m.SecondSearches++
		}
		switch g.Verdict {
		case VerdictCorrect:
			m.Correct++
		case VerdictMissing:
			m.Missing++
		default:
			m.Incorrect++
		}
		switch g.FailedAt {
		case FailedAtSearch:
			m.SearchFailures++
		case FailedAtAnswer:
			m.AnswerFailures++
		}
		if dataset.Queries[i].NoAnswer() {
			m.Unanswerable++
			if g.Verdict == VerdictCorrect {
				m.UnanswerableCorrect++
			}
		}
		if g.Faithfulness != nil {
			claimed++
			m.Faithfulness += *g.Faithfulness
		}
		if g.ContextRecall != nil {
			recalled++
			m.ContextRecall += *g.ContextRecall
		}
	}
	if m.Graded > 0 {
		m.Score = float64(m.Correct-m.Incorrect) / float64(m.Graded)
	}
	if claimed > 0 {
		m.Faithfulness /= float64(claimed)
	}
	if recalled > 0 {
		m.ContextRecall /= float64(recalled)
	}
	report.Answers = &m
	report.scoreTypes()
}

// gradeAnswer answers q the way a new chat would and grades the answer.
func (s *ChatService) gradeAnswer(ctx context.Context, userID string, q evaldata.EvalQuery, kbIDs []string) *AnswerGrade {
	g := &AnswerGrade{}
	fail := func(step string, err error) *AnswerGrade {
		g.Error = step + ": " + err.Error()
		return g
	}
	if len(kbIDs) == 0 {
		return fail("answer", ErrNoEvalKBs)
	}

	req := &ChatRequest{Query: q.Query, KnowledgeBaseIDs: kbIDs}
	req.Provider, req.Model = applyPreferences(ctx, s.llmClients, req.Provider, req.Model)
	pCtx := &chatPipelineContext{request: req, userID: userID, kbType: s.kbType(ctx, kbIDs), eventBus: event.NewEventBus()}
	if err := s.answer(ctx, pCtx); err != nil {
		return fail("answer", err)
	}
	g.Answer = strings.TrimSpace(StripFollowups(pCtx.response.String()))
	g.SecondSearch = pCtx.toolCalls.Inputs()

	reference := q.Reference()
	if q.NoAnswer() {
		reference = noAnswerReference
	}
	sources := pCtx.sourcesText(0)
	fill := strings.NewReplacer("{{.Sources}}", sources, "{{.Question}}", q.Query, "{{.Reference}}", reference, "{{.Answer}}", g.Answer)

	var verdict struct{ Verdict, Reason string }
	if err := s.gradeCall(ctx, req, fill.Replace(verdictPrompt), &verdict); err != nil {
		return fail("grading", err)
	}
	switch verdict.Verdict {
	case VerdictCorrect, VerdictMissing, VerdictIncorrect:
		g.Verdict, g.Reason = verdict.Verdict, verdict.Reason
	default:
		return fail("grading", fmt.Errorf("unknown verdict %q", verdict.Verdict))
	}

	if sources != "" {
		var check sourceCheck
		if err := s.gradeCall(ctx, req, fill.Replace(sourceCheckPrompt), &check); err != nil {
			return fail("checking the sources", err)
		}
		check.apply(g, q.NoAnswer())
	}
	if g.Verdict != VerdictCorrect {
		g.FailedAt = FailedAtAnswer
		facts := q.RequiredFacts()
		haveAll := len(facts) > 0 && evaluateResults(pCtx.rerankResults, facts).rank > 0
		if !q.NoAnswer() && !haveAll && (g.ContextRecall == nil || *g.ContextRecall < 1) {
			g.FailedAt = FailedAtSearch
		}
	}
	return g
}

// sourceCheck is the model's reply to sourceCheckPrompt.
type sourceCheck struct {
	Claims []struct {
		Claim     string `json:"claim"`
		Supported bool   `json:"supported"`
	} `json:"claims"`
	ReferenceFacts []struct {
		Fact      string `json:"fact"`
		InSources bool   `json:"in_sources"`
	} `json:"reference_facts"`
}

func (c sourceCheck) apply(g *AnswerGrade, noAnswer bool) {
	claims, supported := 0, 0
	for _, cl := range c.Claims {
		if !cl.Supported && lacksRE.MatchString(cl.Claim) {
			continue // "the sources do not say" is not a claim
		}
		claims++
		if cl.Supported {
			supported++
		} else {
			g.Unsupported = append(g.Unsupported, cl.Claim)
		}
	}
	if claims > 0 {
		f := float64(supported) / float64(claims)
		g.Faithfulness = &f
	}
	if noAnswer || len(c.ReferenceFacts) == 0 {
		return
	}
	for _, f := range c.ReferenceFacts {
		if !f.InSources {
			g.NotRetrieved = append(g.NotRetrieved, f.Fact)
		}
	}
	r := 1 - float64(len(g.NotRetrieved))/float64(len(c.ReferenceFacts))
	g.ContextRecall = &r
}

// gradeCall asks the user's own chat model and decodes its JSON reply into v.
func (s *ChatService) gradeCall(ctx context.Context, req *ChatRequest, prompt string, v any) error {
	client := s.getLLMClient(ctx, req.Provider)
	if client == nil {
		return ErrNeedModelKey
	}
	reply, err := client.Chat(ctx, []llm.Message{{Role: "user", Content: prompt}}, llm.Options{Model: req.Model, Temperature: 0, MaxTokens: 3000})
	if err != nil {
		return err
	}
	if err := llm.ExtractJSON(reply, v); err != nil {
		return fmt.Errorf("unreadable reply %q: %w", truncate(reply, 200), err)
	}
	return nil
}
