package graph

import (
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/evaldata"
)

// Every right answer must itself be provable by our checks: its names stand
// in the text and its types fit the template.
func TestGraphTestSet_AnswersAreValid(t *testing.T) {
	sets, err := evaldata.LoadGraph()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	count := map[string]int{}
	for _, set := range sets {
		tpl, ok := TemplateByID(set.Template)
		if !ok {
			t.Fatalf("unknown template %q", set.Template)
		}
		count[set.Template] = len(set.Documents)
		for _, doc := range set.Documents {
			if seen[doc.ID] {
				t.Errorf("%s is there twice", doc.ID)
			}
			seen[doc.ID] = true
			words := wordsOf(doc.Text)
			for _, line := range append(append([]string{}, doc.Facts...), doc.Optional...) {
				f, err := evaldata.ParseGraphFact(line)
				if err != nil {
					t.Fatal(err)
				}
				r, ok := tpl.Schema.RelationTypes[f.Type]
				if !ok || (f.Dates != "" && !r.Dates) {
					t.Errorf("%s: %q does not fit the template", doc.ID, line)
				}
				for _, text := range append([]string{f.From, f.To}, yearRe.FindAllString(f.Dates, -1)...) {
					if text != "" && !containsText(words, wordsOf(text)) {
						t.Errorf("%s: %q is not in the text", doc.ID, text)
					}
				}
				if f.Dates != "" && !answerPeriod(f.Dates).valid() {
					t.Errorf("%s: %q is not a period", doc.ID, f.Dates)
				}
			}
		}
	}
	if count["resume"] < 20 || count["research"] < 10 {
		t.Fatalf("the test needs 20 resumes and 10 papers: %v", count)
	}
}

func TestScoreDoc(t *testing.T) {
	doc := evaldata.GraphDoc{
		Facts: []string{
			"Asha Rao | WORKED_AT | Acme Pvt. Ltd. | 2020-01 to 2023-06",
			"Asha Rao | WORKED_AT | Globex | 2018 to 2019",
			"Asha Rao | HAS_SKILL | Kafka",
		},
		Optional: []string{"Asha Rao | HAS_SKILL | Java"},
	}
	e := Extraction{Entities: []Entity{{Type: "person", Name: "Asha Rao"}, {Type: "company", Name: "ACME"}, {Type: "company", Name: "Globex"}, {Type: "skill", Name: "Java"}, {Type: "skill", Name: "Rust"}},
		Facts: []Fact{
			{From: 0, To: 1, Type: "WORKED_AT", Dates: "01/2020 - 06/2023", Period: Period{"2020-01", "2023-06"}},
			{From: 0, To: 2, Type: "WORKED_AT", Dates: "2017 - 2019", Period: Period{"2017", "2019"}},
			{From: 0, To: 3, Type: "HAS_SKILL"},
			{From: 0, To: 4, Type: "HAS_SKILL"}}}
	s, err := ScoreDoc(testSchema(), doc, e)
	if err != nil {
		t.Fatal(err)
	}
	if s.Expected != 3 || s.Found != 2 || s.Kept != 3 || s.Correct != 2 || s.Dated != 2 || s.DatesOK != 1 {
		t.Fatalf("got %+v", s)
	}
	if strings.Join(s.Missing, "") != doc.Facts[2] || len(s.Wrong) != 1 || !strings.Contains(s.Wrong[0], "Rust") || len(s.BadDates) != 1 {
		t.Fatalf("got %+v", s)
	}
}
