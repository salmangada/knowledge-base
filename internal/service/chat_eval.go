package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// The chat evals run the real planner and answer code on fixed, made-up
// documents, so results are comparable between runs and no stored data is
// read. The model comes from ctx (llm.WithClients), as in a request.

const evalKB = "eval-kb"

// ---------- planner eval ----------

type PlannerEvalResult struct {
	Name      string   `json:"name"`
	Question  string   `json:"question"`
	WantOp    []string `json:"want_op"`
	WantDocs  []string `json:"want_docs,omitempty"`
	GotOp     string   `json:"got_op"`
	GotDocs   []string `json:"got_docs,omitempty"`
	Source    string   `json:"source"` // rules (no model call), llm or fallback
	Followups []string `json:"followups,omitempty"`
	// GotSearches are the parts the planner split the question into.
	GotSearches []string `json:"got_searches,omitempty"`
	GotQuery    string   `json:"got_query,omitempty"`
	OpOK        bool     `json:"op_ok"`
	DocsOK      bool     `json:"docs_ok"`
	PartsOK     bool     `json:"parts_ok"` // split exactly when it should be
	QueryOK     bool     `json:"query_ok"` // nothing of an earlier question in it
}

type PlannerEvalReport struct {
	Cases        int     `json:"cases"`
	OpAccuracy   float64 `json:"op_accuracy"`
	DocsAccuracy float64 `json:"docs_accuracy"`
	BothAccuracy float64 `json:"both_accuracy"`
	// PartsAccuracy is the share of questions split into searches exactly
	// when they ask separate things.
	PartsAccuracy float64             `json:"parts_accuracy"`
	QueryAccuracy float64             `json:"query_accuracy"`
	ModelCalls    int                 `json:"model_calls"`
	Fallbacks     int                 `json:"fallbacks"`
	Results       []PlannerEvalResult `json:"results"`
}

// evalDocs serves the eval catalog as the knowledge base's ready documents.
type evalDocs struct {
	repository.DocumentRepository
	docs []*models.Document
}

func (e *evalDocs) ListByUserAndStatus(context.Context, string, string, models.DocumentStatus) ([]*models.Document, error) {
	return e.docs, nil
}

// RunPlannerEval plans every case with the app's planner (planQuestion:
// gate, catalog, model call and resolvePlan) and scores the operation and
// the documents chosen.
func RunPlannerEval(ctx context.Context, base *config.Config, data evaldata.PlannerDataset) PlannerEvalReport {
	cfg := *base
	cfg.Conversation.EnablePlanner = true
	cfg.Conversation.EnableRewrite = false // a lookup's rewrite is not what is measured

	var report PlannerEvalReport
	var opOK, docsOK, both, partsOK, queryOK int
	for _, tc := range data.Cases {
		ids, titles := map[string]string{}, map[string]string{} // title → id, id → title
		var docs []*models.Document
		for i, d := range data.Catalog {
			if len(tc.Catalog) > 0 && !containsString(tc.Catalog, d.Title) {
				continue
			}
			id := fmt.Sprintf("doc-%d", i+1)
			ids[d.Title], titles[id] = id, d.Title
			docs = append(docs, &models.Document{
				ID: id, KnowledgeBaseID: evalKB, Title: d.Title, FileName: d.Title,
				Summary: d.Summary, ChunkCount: 40, Status: models.DocStatusReady,
			})
		}
		s := &ChatService{docRepo: &evalDocs{docs: docs}, config: &cfg}

		pCtx := &chatPipelineContext{
			request: &ChatRequest{Query: tc.Question, KnowledgeBaseIDs: []string{evalKB}, DocumentIDs: idsFor(tc.Selected, ids)},
			userID:  "eval",
			kbType:  "general",
		}
		for _, turn := range tc.History {
			refs := make([]map[string]string, 0, len(turn.Cited))
			for _, id := range idsFor(turn.Cited, ids) {
				refs = append(refs, map[string]string{"document_id": id})
			}
			refJSON, _ := json.Marshal(refs)
			pCtx.history = append(pCtx.history,
				llm.Message{Role: "user", Content: turn.Question},
				llm.Message{Role: "assistant", Content: turn.Answer})
			pCtx.rawMessages = append(pCtx.rawMessages,
				&models.Message{Role: models.RoleUser, Content: turn.Question, References: "[]"},
				&models.Message{Role: models.RoleAssistant, Content: turn.Answer, References: string(refJSON)})
		}

		plan := s.planQuestion(ctx, pCtx)
		res := PlannerEvalResult{
			Name: tc.Name, Question: tc.Question, WantOp: tc.WantOp, WantDocs: tc.WantDocs,
			GotOp: string(plan.Op), Source: plan.Source, Followups: plan.Followups, GotSearches: plan.Searches, GotQuery: plan.Query,
		}
		for _, id := range plan.DocumentIDs {
			res.GotDocs = append(res.GotDocs, titles[id])
		}
		res.OpOK = containsString(tc.WantOp, res.GotOp)
		res.PartsOK = (len(plan.Searches) > 0) == tc.WantParts
		planned := strings.ToLower(strings.Join(append([]string{plan.Query}, plan.Searches...), "\n"))
		res.QueryOK = !slices.ContainsFunc(tc.QueryWithout, func(w string) bool { return strings.Contains(planned, w) })
		res.DocsOK = true
		if len(tc.WantDocs) > 0 {
			res.DocsOK = sameSet(res.GotDocs, tc.WantDocs)
		}
		if len(tc.DocsWithin) > 0 {
			for _, d := range res.GotDocs {
				res.DocsOK = res.DocsOK && containsString(tc.DocsWithin, d)
			}
		}
		if res.GotOp == string(PlanClarify) && len(res.Followups) == 0 {
			res.DocsOK = false // a clarifying reply must offer choices
		}

		if res.Source != "rules" {
			report.ModelCalls++
		}
		if res.Source == "fallback" {
			report.Fallbacks++
		}
		if res.OpOK {
			opOK++
		}
		if res.DocsOK {
			docsOK++
		}
		if res.OpOK && res.DocsOK {
			both++
		}
		if res.PartsOK {
			partsOK++
		}
		if res.QueryOK {
			queryOK++
		}
		report.Results = append(report.Results, res)
	}
	report.Cases = len(data.Cases)
	if n := float64(report.Cases); n > 0 {
		report.OpAccuracy, report.DocsAccuracy, report.BothAccuracy = float64(opOK)/n, float64(docsOK)/n, float64(both)/n
		report.PartsAccuracy, report.QueryAccuracy = float64(partsOK)/n, float64(queryOK)/n
	}
	return report
}

func idsFor(titles []string, ids map[string]string) []string {
	var out []string
	for _, t := range titles {
		if id, ok := ids[t]; ok {
			out = append(out, id)
		}
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// ---------- answer eval ----------

type AnswerEvalResult struct {
	Name             string   `json:"name"`
	Question         string   `json:"question"`
	Answer           string   `json:"answer"`
	Facts            []string `json:"facts,omitempty"`
	FactsFound       []bool   `json:"facts_found,omitempty"`
	Unsupported      []string `json:"unsupported,omitempty"`
	Unanswerable     bool     `json:"unanswerable,omitempty"`
	Declined         bool     `json:"declined"`
	Citations        []int    `json:"citations,omitempty"`
	InvalidCitations []int    `json:"invalid_citations,omitempty"`
	MissingCitations []int    `json:"missing_citations,omitempty"`
	FactsOK          bool     `json:"facts_ok"`
	Faithful         bool     `json:"faithful"`
	CitationsOK      bool     `json:"citations_ok"`
	DeclineOK        bool     `json:"decline_ok"` // only scored for unanswerable cases
	Error            string   `json:"error,omitempty"`
}

type AnswerEvalReport struct {
	Cases            int                `json:"cases"`
	FactRecall       float64            `json:"fact_recall"`       // required facts stated / all required facts
	AllFactsRate     float64            `json:"all_facts_rate"`    // answerable cases stating every fact
	Faithfulness     float64            `json:"faithfulness"`      // cases with no unsupported claim
	CitationAccuracy float64            `json:"citation_accuracy"` // cases citing only real sources, and the required ones
	DeclineAccuracy  float64            `json:"decline_accuracy"`  // unanswerable cases that said so
	ModelCalls       int                `json:"model_calls"`
	Results          []AnswerEvalResult `json:"results"`
}

const answerJudgePrompt = `You are grading an answer written by an assistant that must answer only from the numbered sources below.

Sources:
{{.Sources}}

Question: {{.Question}}

Answer to grade:
"""
{{.Answer}}
"""

Required facts (numbered):
{{.Facts}}

What counts as supported: a statement that restates, combines or compares facts the sources state, even in other words. Unsupported: knowledge, advice, judgments, ratings or recommendations the sources do not state. Never list citations, headings, or a statement that the sources do not contain something.

Reply with JSON only, no prose:
{"facts": [true or false for each required fact, in order: does the answer state it (same meaning, any wording)?],
 "unsupported": [each statement in the answer that the sources do not support],
 "declined": true if the answer says the sources do not contain the answer to the question or to part of it, else false}`

var citationRE = regexp.MustCompile(`\[(\d+(?:\s*,\s*\d+)*)\]`)

// lacksRE matches statements that only say the sources lack something,
// which small judge models list as unsupported despite the prompt.
var lacksRE = regexp.MustCompile(`(?i)\b(does not|doesn't|do not|don't) (contain|include|mention|specify|provide|say|state)|\bnot (provided|mentioned|specified|included|stated|available|covered)\b|\bno (information|details|mention)\b`)

// RunAnswerEval answers every case with the app's answer path (formatContext
// and streamGenerate: the configured prompts, task notes and temperature)
// over the case's fixed sources, then checks citations itself and has
// judgeModel grade facts, unsupported claims and declining.
func RunAnswerEval(ctx context.Context, base *config.Config, judgeModel string, data evaldata.AnswerDataset) AnswerEvalReport {
	s := &ChatService{config: base}
	var report AnswerEvalReport
	var factsTotal, factsFound, allFacts, answerable, faithful, citesOK, unanswerable, declinedOK int

	for _, tc := range data.Cases {
		res := AnswerEvalResult{Name: tc.Name, Question: tc.Question, Facts: tc.Facts, Unanswerable: tc.Unanswerable}
		pCtx := &chatPipelineContext{
			request:        &ChatRequest{Query: tc.Question},
			kbType:         "general",
			rewrittenQuery: tc.Question,
			docTitles:      map[string]string{},
			eventBus:       event.NewEventBus(),
		}
		for i, src := range tc.Sources {
			id := fmt.Sprintf("src-%d", i+1)
			pCtx.docTitles[id] = src.Title
			pCtx.rerankResults = append(pCtx.rerankResults, &vectorstore.SearchResult{
				ID: id, ChunkID: id, DocumentID: id, Content: src.Text, Score: 0.9,
			})
		}
		switch tc.Task {
		case "summarize":
			pCtx.taskNote = taskSummarizeWhole
		case "compare":
			pCtx.taskNote = taskCompare
		}
		s.formatContext(pCtx)

		report.ModelCalls++
		if err := s.streamGenerate(ctx, pCtx); err != nil {
			res.Error = "answer: " + err.Error()
			report.Results = append(report.Results, res)
			continue
		}
		res.Answer = strings.TrimSpace(StripFollowups(pCtx.response.String()))

		res.Citations, res.InvalidCitations = citationsIn(res.Answer, len(tc.Sources))
		for _, n := range tc.MustCite {
			if !containsInt(res.Citations, n) {
				res.MissingCitations = append(res.MissingCitations, n)
			}
		}
		res.CitationsOK = len(res.InvalidCitations) == 0 && len(res.MissingCitations) == 0 &&
			(tc.Unanswerable || len(res.Citations) > 0)

		report.ModelCalls++
		verdict, err := s.judgeAnswer(ctx, judgeModel, tc, res.Answer)
		if err != nil {
			res.Error = "judge: " + err.Error()
			report.Results = append(report.Results, res)
			continue
		}
		res.FactsFound, res.Declined = verdict.Facts, verdict.Declined
		for _, u := range verdict.Unsupported {
			if !lacksRE.MatchString(u) {
				res.Unsupported = append(res.Unsupported, u)
			}
		}
		res.Faithful = len(res.Unsupported) == 0
		res.FactsOK = len(tc.Facts) == len(res.FactsFound)
		for _, ok := range res.FactsFound {
			res.FactsOK = res.FactsOK && ok
			if ok {
				factsFound++
			}
		}
		factsTotal += len(tc.Facts)
		if tc.Unanswerable {
			unanswerable++
			res.DeclineOK = res.Declined
			if res.DeclineOK {
				declinedOK++
			}
		} else {
			answerable++
			if res.FactsOK {
				allFacts++
			}
		}
		if res.Faithful {
			faithful++
		}
		if res.CitationsOK {
			citesOK++
		}
		report.Results = append(report.Results, res)
	}

	report.Cases = len(data.Cases)
	ratio := func(a, b int) float64 {
		if b == 0 {
			return 0
		}
		return float64(a) / float64(b)
	}
	report.FactRecall = ratio(factsFound, factsTotal)
	report.AllFactsRate = ratio(allFacts, answerable)
	report.Faithfulness = ratio(faithful, report.Cases)
	report.CitationAccuracy = ratio(citesOK, report.Cases)
	report.DeclineAccuracy = ratio(declinedOK, unanswerable)
	return report
}

type answerVerdict struct {
	Facts       []bool   `json:"facts"`
	Unsupported []string `json:"unsupported"`
	Declined    bool     `json:"declined"`
}

func (s *ChatService) judgeAnswer(ctx context.Context, model string, tc evaldata.AnswerCase, answer string) (answerVerdict, error) {
	var v answerVerdict
	client := s.getLLMClient(ctx, "")
	if client == nil {
		return v, ErrNeedModelKey
	}
	var sources, facts strings.Builder
	for i, src := range tc.Sources {
		fmt.Fprintf(&sources, "[%d] %s\n%s\n\n", i+1, src.Title, src.Text)
	}
	for i, f := range tc.Facts {
		fmt.Fprintf(&facts, "%d. %s\n", i+1, f)
	}
	if len(tc.Facts) == 0 {
		facts.WriteString("(none)\n")
	}
	prompt := strings.NewReplacer(
		"{{.Sources}}", strings.TrimSpace(sources.String()),
		"{{.Question}}", tc.Question,
		"{{.Answer}}", answer,
		"{{.Facts}}", strings.TrimSpace(facts.String()),
	).Replace(answerJudgePrompt)
	resp, err := client.Chat(ctx, []llm.Message{{Role: "user", Content: prompt}},
		llm.Options{Model: model, Temperature: 0, MaxTokens: 800})
	if err != nil {
		return v, err
	}
	if err := llm.ExtractJSON(resp, &v); err != nil {
		return v, fmt.Errorf("unreadable verdict %q: %w", truncate(resp, 200), err)
	}
	if len(v.Facts) != len(tc.Facts) {
		return v, fmt.Errorf("verdict has %d facts, want %d", len(v.Facts), len(tc.Facts))
	}
	return v, nil
}

// citationsIn returns the distinct source numbers cited as [n] or [n, m],
// and those outside 1..sources.
func citationsIn(answer string, sources int) (cited, invalid []int) {
	seen := map[int]bool{}
	for _, m := range citationRE.FindAllStringSubmatch(answer, -1) {
		for _, part := range strings.Split(m[1], ",") {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil || seen[n] {
				continue
			}
			seen[n] = true
			cited = append(cited, n)
			if n < 1 || n > sources {
				invalid = append(invalid, n)
			}
		}
	}
	sort.Ints(cited)
	sort.Ints(invalid)
	return cited, invalid
}

func containsInt(list []int, n int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}
