// Package evaldata embeds the golden datasets used by the evaluation harness
// and defines their format.
package evaldata

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed golden.json
var goldenJSON []byte

// EvalQuery is one golden question. Evidence lists the accepted wordings of
// the one fact that answers it. A question that needs several facts lists
// them in Facts instead, each with its own accepted wordings.
type EvalQuery struct {
	Query            string       `json:"query"`
	KnowledgeBaseIDs []string     `json:"knowledge_base_ids,omitempty"`
	Evidence         StringList   `json:"evidence"`
	Facts            []StringList `json:"facts,omitempty"`
	ExpectedAnswer   Text         `json:"expected_answer,omitempty"`
	QuestionType     string       `json:"question_type,omitempty"`
	// Unanswerable means the documents do not have the answer, so the chat
	// should say so. question_type "unanswerable" means the same.
	Unanswerable bool `json:"unanswerable,omitempty"`
}

// NoAnswer reports whether the documents are known not to answer q.
func (q EvalQuery) NoAnswer() bool {
	return q.Unanswerable || q.QuestionType == "unanswerable"
}

// RequiredFacts are the facts a passage list must contain to answer q, each
// as its accepted wordings; none for a question search can't be scored on.
func (q EvalQuery) RequiredFacts() []StringList {
	if q.NoAnswer() {
		return nil
	}
	facts := q.Facts
	if len(facts) == 0 {
		facts = []StringList{q.Evidence}
	}
	var out []StringList
	for _, wordings := range facts {
		var kept StringList
		for _, w := range wordings {
			if strings.TrimSpace(w) != "" {
				kept = append(kept, w)
			}
		}
		if len(kept) > 0 {
			out = append(out, kept)
		}
	}
	return out
}

// Reference is the right answer to grade against: the expected answer, else
// the required facts.
func (q EvalQuery) Reference() string {
	if q.ExpectedAnswer != "" {
		return string(q.ExpectedAnswer)
	}
	var facts []string
	for _, wordings := range q.RequiredFacts() {
		facts = append(facts, wordings[0])
	}
	return strings.Join(facts, "; ")
}

// Text accepts any JSON value as text, so an answer written as a number loads.
type Text string

func (t *Text) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil { // null leaves it empty
		*t = Text(strings.TrimSpace(s))
		return nil
	}
	*t = Text(data)
	return nil
}

// StringList accepts either a JSON string or an array of strings, so the
// hand-edited golden dataset stays forgiving to write.
type StringList []string

func (s *StringList) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*s = []string{single}
		return nil
	}

	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	*s = list
	return nil
}

// TwoPartQuery asks separate things. Search is what the planner would search
// for that part; the answer needs the evidence of every part.
type TwoPartQuery struct {
	Query string         `json:"query"`
	Parts []QuestionPart `json:"parts"`
}

type QuestionPart struct {
	Search   string     `json:"search"`
	Evidence StringList `json:"evidence"`
}

type Dataset struct {
	DefaultKBIDs []string       `json:"default_kb_ids"`
	Queries      []EvalQuery    `json:"queries"`
	TwoPart      []TwoPartQuery `json:"two_part,omitempty"`
}

func Load() (Dataset, error) {
	var dataset Dataset
	if err := json.Unmarshal(goldenJSON, &dataset); err != nil {
		return dataset, err
	}
	return dataset, nil
}

//go:embed planner.json
var plannerJSON []byte

//go:embed answers.json
var answersJSON []byte

// PlannerDoc is a document in the planner eval's catalog.
type PlannerDoc struct {
	Title   string `json:"title"`
	Summary string `json:"summary,omitempty"`
}

// PlannerTurn is an earlier question and answer; Cited are the titles of
// the documents the answer referenced.
type PlannerTurn struct {
	Question string   `json:"question"`
	Answer   string   `json:"answer"`
	Cited    []string `json:"cited,omitempty"`
}

// PlannerCase is one question with the plans that count as right. WantOp
// lists the acceptable operations; WantDocs, when set, is the exact set of
// documents (by title); DocsWithin, when set, bounds them. WantParts means the
// question asks separate things that need a search each. QueryWithout are
// words of the conversation that must not get into the planned query.
type PlannerCase struct {
	Name       string        `json:"name"`
	Catalog    []string      `json:"catalog,omitempty"` // titles; default: the whole catalog
	Selected   []string      `json:"selected,omitempty"`
	History    []PlannerTurn `json:"history,omitempty"`
	Question   string        `json:"question"`
	WantOp     []string      `json:"want_op"`
	WantDocs   []string      `json:"want_docs,omitempty"`
	DocsWithin []string      `json:"docs_within,omitempty"`
	WantParts  bool          `json:"want_parts,omitempty"`

	QueryWithout []string `json:"query_without,omitempty"`
}

type PlannerDataset struct {
	Catalog []PlannerDoc  `json:"catalog"`
	Cases   []PlannerCase `json:"cases"`
}

// AnswerSource is one passage given to the answer model, as Source [n].
type AnswerSource struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// AnswerCase is a question with fixed sources. Facts are what a right
// answer states; Unanswerable means the sources do not answer it, so the
// answer should say so. MustCite lists source numbers the answer must cite.
// Task is "", "summarize" or "compare", as the planner would set it.
type AnswerCase struct {
	Name         string         `json:"name"`
	Question     string         `json:"question"`
	Task         string         `json:"task,omitempty"`
	Sources      []AnswerSource `json:"sources"`
	Facts        []string       `json:"facts,omitempty"`
	Unanswerable bool           `json:"unanswerable,omitempty"`
	MustCite     []int          `json:"must_cite,omitempty"`
}

type AnswerDataset struct {
	Cases []AnswerCase `json:"cases"`
}

func LoadPlanner() (PlannerDataset, error) {
	var d PlannerDataset
	err := json.Unmarshal(plannerJSON, &d)
	return d, err
}

func LoadAnswers() (AnswerDataset, error) {
	var d AnswerDataset
	err := json.Unmarshal(answersJSON, &d)
	return d, err
}
