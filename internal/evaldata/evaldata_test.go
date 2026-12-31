package evaldata

import (
	"encoding/json"
	"reflect"
	"testing"
)

func parseQuery(t *testing.T, s string) EvalQuery {
	t.Helper()
	var q EvalQuery
	if err := json.Unmarshal([]byte(s), &q); err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return q
}

func TestRequiredFacts(t *testing.T) {
	for name, tc := range map[string]struct {
		json string
		want []StringList
	}{
		"evidence is one fact in any of its wordings": {
			`{"query":"q","evidence":["Team A owns x","Owning team: Team A"]}`,
			[]StringList{{"Team A owns x", "Owning team: Team A"}},
		},
		"every fact is needed, each in any wording": {
			`{"query":"q","evidence":["ignored"],"facts":["x uses y",["Team B owns y","y: Team B"]]}`,
			[]StringList{{"x uses y"}, {"Team B owns y", "y: Team B"}},
		},
		"blank wordings and facts are dropped": {
			`{"query":"q","facts":["", [" ","a"]]}`,
			[]StringList{{"a"}},
		},
		"no evidence":              {`{"query":"q","evidence":[]}`, nil},
		"unanswerable has none":    {`{"query":"q","evidence":["x"],"unanswerable":true}`, nil},
		"unanswerable by its type": {`{"query":"q","evidence":["x"],"question_type":"unanswerable"}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := parseQuery(t, tc.json).RequiredFacts(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("facts = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReference_IsTheExpectedAnswerElseTheFacts(t *testing.T) {
	for in, want := range map[string]string{
		`{"expected_answer":"Team B.","evidence":["x"]}`:        "Team B.",
		`{"expected_answer":48,"evidence":["x"]}`:               "48", // hand-written files are forgiving
		`{"expected_answer":null,"facts":["a",["b","also b"]]}`: "a; b",
		`{"query":"q"}`: "",
	} {
		if got := parseQuery(t, in).Reference(); got != want {
			t.Errorf("%s: reference %q, want %q", in, got, want)
		}
	}
}
