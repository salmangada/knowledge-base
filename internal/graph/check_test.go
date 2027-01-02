package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
)

func window(texts ...string) Window {
	w := Window{}
	for i, text := range texts {
		w.Passages = append(w.Passages, Passage{No: i + 1, ChunkID: fmt.Sprintf("c%d", i+1), Page: i + 1, Text: text})
	}
	return w
}

func check(t *testing.T, w Window, reply string) Extraction {
	t.Helper()
	var r modelReply
	if err := json.Unmarshal([]byte(reply), &r); err != nil {
		t.Fatal(err)
	}
	return checkReply(testSchema(), w, r, nil)
}

func droppedOnly(t *testing.T, e Extraction, reason string) {
	t.Helper()
	if len(e.Dropped) != 1 || e.Dropped[reason] != 1 {
		t.Fatalf("want one %q, got %v", reason, e.Dropped)
	}
}

const resumeText = `**Asha Rao**
asha@example.com | +91 98765 43210

## Experience
Senior Engineer
Acme Pvt. Ltd., Pune          Jan 2020 - Jun 2023
- Built order pipelines on Kafka handling 2M events a day`

func TestCheck_KeepsProvenFacts(t *testing.T) {
	e := check(t, window(resumeText), `{"subject":"Asha Rao","entities":[
		{"type":"person","name":"Asha Rao","details":[{"name":"email","value":"asha@example.com"}]},
		{"type":"company","name":"Acme Pvt. Ltd."},
		{"type":"skill","name":"Kafka"}],"facts":[
		{"from":"Asha Rao","type":"WORKED_AT","to":"Acme Pvt. Ltd.","details":[{"name":"title","value":"Senior Engineer"}],"dates":"Jan 2020 - Jun 2023","start":"2020-01","end":"2023-06","line":5},
		{"from":"Asha Rao","type":"HAS_SKILL","to":"Kafka","details":[],"dates":"","start":"","end":"","line":6}]}`)
	if len(e.Dropped) != 0 || len(e.Entities) != 3 || len(e.Facts) != 2 {
		t.Fatalf("got %+v", e)
	}
	if s := e.SubjectOf(); s == nil || s.Name != "Asha Rao" {
		t.Fatalf("subject %+v", s)
	}
	job := e.Facts[0]
	if job.Attrs["title"] != "Senior Engineer" || job.Dates != "Jan 2020 - Jun 2023" || job.Period != (Period{"2020-01", "2023-06"}) || job.ChunkID != "c1" || job.Page != 1 || job.Confidence != confidenceOne {
		t.Fatalf("job %+v", job)
	}
	if job.Quote != "Acme Pvt. Ltd., Pune Jan 2020 - Jun 2023" {
		t.Fatalf("the quote is the line of the document, got %q", job.Quote)
	}
	// The phone was left out by the model and is the only one in the file.
	if e.Entities[0].Attrs["phone"] != "9876543210" {
		t.Fatalf("attrs %v", e.Entities[0].Attrs)
	}
}

// Years and codes near the name are not a second phone number, nor the only one.
func TestCheck_YearsAreNotAPhoneNumber(t *testing.T) {
	for text, want := range map[string]string{
		"Asha Rao\n+91 98765 43210\nB.Tech, 2011 - 2015\nM.Tech, 2016-2018": "9876543210",
		"Asha Rao\nB.Tech, 2011 - 2015":                                     "",
		"Asha Rao\nPaper 10.1145/3292500.3330701, 01.2019 - 12.2020":        "",
	} {
		e := check(t, window(text), `{"subject":"Asha Rao","entities":[{"type":"person","name":"Asha Rao"}],"facts":[]}`)
		if got := e.Entities[0].Attrs["phone"]; got != want {
			t.Errorf("%q: phone %q, want %q", text, got, want)
		}
	}
}

func TestCheck_ConfidenceIsHigherWhenTheLineNamesBoth(t *testing.T) {
	e := check(t, window("Asha Rao joined Acme in 2020."), `{"entities":[{"type":"person","name":"Asha Rao"},{"type":"company","name":"Acme"}],
		"facts":[{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","line":1}]}`)
	if len(e.Facts) != 1 || e.Facts[0].Confidence != confidenceBoth {
		t.Fatalf("got %+v", e)
	}
}

func TestCheck_DropsWhatTheTextDoesNotProve(t *testing.T) {
	things := `{"entities":[{"type":"person","name":"Asha Rao"},{"type":"company","name":"Acme"},{"type":"skill","name":"Kafka"}],"facts":[`
	var filler []string
	for i := range 2 * quoteReach {
		filler = append(filler, fmt.Sprintf("word%d", i))
	}
	far := "Asha Rao\n" + strings.Join(filler, " ") + "\nmiddle\n" + strings.Join(filler, " ") + "\nAcme and Kafka"
	for name, tc := range map[string]struct{ text, reply, reason string }{
		"a line that is not there": {"", things + `{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","line":99}]}`, dropNoLine},
		"no line":                  {"", things + `{"from":"Asha Rao","type":"WORKED_AT","to":"Acme"}]}`, dropNoLine},
		"a line about other text":  {far, things + `{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","line":3}]}`, dropLineUnrelated},
		"invented name":            {"", `{"entities":[{"type":"company","name":"Globex"}],"facts":[]}`, dropNotInText},
		"unknown type":             {"", `{"entities":[{"type":"planet","name":"Acme"}],"facts":[]}`, dropUnknownType},
		"unknown connection":       {"", things + `{"from":"Asha Rao","type":"FOUNDED","to":"Acme","line":5}]}`, dropUnknownType},
		"not between these":        {"", things + `{"from":"Acme","type":"HAS_SKILL","to":"Kafka","line":6}]}`, dropUnknownLink},
		"connects to itself":       {"", things + `{"from":"","type":"WORKED_AT","to":"Acme","line":5}]}`, dropNoThing},
		"invented email":           {"", `{"entities":[{"type":"company","name":"Acme"},{"type":"person","name":"Asha Rao","details":[{"name":"email","value":"ceo@acme.com"}]}],"facts":[]}`, dropDetail},
		"years from nowhere":       {"", things + `{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","dates":"2011 - 2013","start":"2011","end":"2013","line":5}]}`, dropDates},
		"a period of other years":  {"", things + `{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","dates":"Jan 2020 - Jun 2023","start":"2019-01","end":"2023-06","line":5}]}`, dropDates},
		"a period that is none":    {"", things + `{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","dates":"Jan 2020 - Jun 2023","start":"2020-01","end":"June","line":5}]}`, dropDates},
		"title from nowhere":       {"", things + `{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","details":[{"name":"title","value":"Chief Wizard"}],"line":5}]}`, dropDetail},
	} {
		t.Run(name, func(t *testing.T) {
			text := tc.text
			if text == "" {
				text = resumeText
			}
			droppedOnly(t, check(t, window(text), tc.reply), tc.reason)
		})
	}
}

// Dates in any language: the model says what they mean, the text what they are.
func TestCheck_PeriodOfTheDates(t *testing.T) {
	for _, tc := range []struct {
		dates, start, end string
		want              Period
	}{
		{"seit Oktober 2022", "2022-10", "present", Period{"2022-10", present}},
		{"in March 2025", "2025-03", "", Period{"2025-03", ""}},
		{"Jan '20 - Jun '23", "2020-01", "2023-06", Period{"2020-01", "2023-06"}},
	} {
		reply := fmt.Sprintf(`{"entities":[{"type":"person","name":"Asha Rao"},{"type":"company","name":"Acme"}],
			"facts":[{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","dates":%q,"start":%q,"end":%q,"line":1}]}`, tc.dates, tc.start, tc.end)
		e := check(t, window("Asha Rao, Acme, "+tc.dates), reply)
		if len(e.Facts) != 1 || e.Facts[0].Period != tc.want || e.Facts[0].Dates != tc.dates || len(e.Dropped) != 0 {
			t.Errorf("%q: got %+v", tc.dates, e)
		}
	}
}

// A connection may name what the list left out, when its type is certain and
// the text has it.
func TestCheck_AddsWhatOnlyAConnectionNames(t *testing.T) {
	e := check(t, window("Asha Rao\nSkills: Kafka, Go"), `{"subject":"Asha Rao","entities":[{"type":"person","name":"Asha Rao"}],"facts":[
		{"from":"Asha Rao","type":"HAS_SKILL","to":"Kafka","line":2},{"from":"asha rao","type":"HAS_SKILL","to":"Go","line":2},
		{"from":"Asha Rao","type":"HAS_SKILL","to":"Rust","line":2}]}`)
	if len(e.Facts) != 2 || len(e.Entities) != 3 || e.Entities[2].Type != "skill" || e.Dropped[dropNotInText] != 1 || e.Dropped[dropNoThing] != 1 {
		t.Fatalf("got %+v", e)
	}
}

// A name that two people have does not say whose job it is.
func TestCheck_NameOfTwoPeople(t *testing.T) {
	e := check(t, window("Rahul Sharma a@example.com\nRahul Sharma b@example.com\nRahul Sharma works at Acme"), `{"entities":[
		{"type":"person","name":"Rahul Sharma","details":[{"name":"email","value":"a@example.com"}]},
		{"type":"person","name":"Rahul Sharma","details":[{"name":"email","value":"b@example.com"}]},
		{"type":"company","name":"Acme"}],"facts":[{"from":"Rahul Sharma","type":"WORKED_AT","to":"Acme","line":3}]}`)
	if len(e.Facts) != 0 || len(e.Entities) != 3 || e.Dropped[dropNoThing] != 1 {
		t.Fatalf("got %+v", e)
	}
}

func TestCheck_QuoteComesFromTheNumberedLine(t *testing.T) {
	e := check(t, window("Asha Rao\n\n|---|---|", "Hello.\nWorked at Acme since 2020."), `{"entities":[{"type":"person","name":"Asha Rao"},{"type":"company","name":"Acme"}],
		"facts":[{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","line":"3"}]}`)
	if len(e.Facts) != 1 || e.Facts[0].ChunkID != "c2" || e.Facts[0].Page != 2 || e.Facts[0].Quote != "Worked at Acme since 2020" {
		t.Fatalf("lines without words are not counted: %+v", e)
	}
}

func TestCheck_WidensTheEvidenceToTheNameNextToIt(t *testing.T) {
	e := check(t, window(resumeText), `{"subject":"Asha Rao","entities":[{"type":"person","name":"Asha Rao"},{"type":"company","name":"Acme Pvt. Ltd."}],
		"facts":[{"from":"Asha Rao","type":"WORKED_AT","to":"Acme Pvt. Ltd.","line":4}]}`)
	if len(e.Facts) != 1 || e.Facts[0].Quote != "Senior Engineer Acme Pvt. Ltd" {
		t.Fatalf("got %+v", e)
	}
}

func TestCheck_TurnsABackwardConnectionRound(t *testing.T) {
	e := check(t, window("Asha Rao works at Acme"), `{"entities":[{"type":"person","name":"Asha Rao"},{"type":"company","name":"Acme"}],
		"facts":[{"from":"Acme","type":"WORKED_AT","to":"Asha Rao","line":1}]}`)
	if len(e.Facts) != 1 || e.Entities[e.Facts[0].From].Name != "Asha Rao" {
		t.Fatalf("got %+v", e)
	}
}

// A referee's email must not become the candidate's: it would join two people.
func TestCheck_EmailOfSomeoneElse(t *testing.T) {
	w := window("Asha Rao\nEngineer at Acme", "References\nBen Cole, ben@example.com")
	e := check(t, w, `{"subject":"Asha Rao","entities":[
		{"type":"person","name":"Asha Rao","details":[]},
		{"type":"person","name":"Ben Cole","details":[{"name":"email","value":"ben@example.com"}]}],"facts":[]}`)
	if got := e.Entities[0].Attrs["email"]; got != "" {
		t.Fatalf("the subject got the referee's email: %q", got)
	}
	if e.Entities[1].Attrs["email"] != "ben@example.com" {
		t.Fatalf("the referee lost their email: %+v", e.Entities[1])
	}

	// The model gives the subject's email to another person, far from it.
	w = window("Asha Rao\nasha@example.com", "Mentored by Ben Cole")
	e = check(t, w, `{"subject":"Asha Rao","entities":[{"type":"person","name":"Asha Rao"},
		{"type":"person","name":"Ben Cole","details":[{"name":"email","value":"asha@example.com"}]}],"facts":[]}`)
	if e.Entities[1].Attrs["email"] != "" || e.Entities[0].Attrs["email"] != "asha@example.com" {
		t.Fatalf("got %+v", e.Entities)
	}
}

func TestCheck_SymbolsInSkillNames(t *testing.T) {
	e := check(t, window("Asha Rao. Skills: C++, C#, Node.js, CI/CD"), `{"entities":[
		{"type":"skill","name":"C"},{"type":"skill","name":"C++"},{"type":"skill","name":"C#"},
		{"type":"skill","name":"NodeJS"},{"type":"skill","name":"CI/CD"}],"facts":[]}`)
	var names []string
	for _, x := range e.Entities {
		names = append(names, x.Name)
	}
	if strings.Join(names, " ") != "C++ C# NodeJS CI/CD" || e.Dropped[dropNotInText] != 1 {
		t.Fatalf("C is not in the text: %v %v", names, e.Dropped)
	}
}

func TestCombine(t *testing.T) {
	person := Entity{Type: "person", Name: "Asha Rao", ChunkIDs: []string{"c1"}}
	first := Extraction{Subject: 0, Entities: []Entity{person, {Type: "company", Name: "Contoso Media Group (CMG)", ChunkIDs: []string{"c1"}}},
		Facts:   []Fact{{From: 0, To: 1, Type: "WORKED_AT", Confidence: 0.9, Quote: "no dates"}},
		Dropped: map[string]int{dropDetail: 1}}
	second := Extraction{Subject: -1, Entities: []Entity{
		{Type: "company", Name: "CMG", Attrs: map[string]string{"x": "1"}, ChunkIDs: []string{"c5"}},
		{Type: "person", Name: "ASHA RAO", ChunkIDs: []string{"c5"}}},
		Facts: []Fact{
			{From: 1, To: 0, Type: "WORKED_AT", Dates: "Jan 2020 - Jun 2021", Period: Period{"2020-01", "2021-06"}, Confidence: 0.7},
			{From: 1, To: 0, Type: "WORKED_AT", Dates: "01/2020 to 06/2021", Period: Period{"2020-01", "2021-06"}, Confidence: 0.9},
			{From: 1, To: 0, Type: "WORKED_AT", Dates: "2023 - Present", Period: Period{"2023", present}, Confidence: 0.7}},
		Dropped: map[string]int{dropDetail: 2}}
	e := Combine(testSchema(), []Extraction{first, second})
	if len(e.Entities) != 2 || e.Subject != 0 || e.Dropped[dropDetail] != 3 {
		t.Fatalf("got %+v", e)
	}
	if !slices.Equal(e.Entities[1].ChunkIDs, []string{"c1", "c5"}) || e.Entities[1].Attrs["x"] != "1" {
		t.Fatalf("company %+v", e.Entities[1])
	}
	if len(e.Facts) != 2 || e.Facts[0].Dates != "01/2020 to 06/2021" || e.Facts[1].Dates != "2023 - Present" {
		t.Fatalf("two stays at one company are two facts, the same stay is one: %+v", e.Facts)
	}
}

func TestWindows(t *testing.T) {
	long := strings.Repeat("x ", windowChars/4)
	got := Windows([]*models.Chunk{{ID: "a", Content: long, Metadata: `{"page":1}`}, {ID: "b", Content: " "}, {ID: "c", Content: long, Metadata: `{"page":2}`}, {ID: "d", Content: "end", Metadata: "bad"}})
	if len(got) != 2 || len(got[0].Passages) != 2 || got[0].Passages[1].Page != 2 || got[1].No != 1 || got[1].Passages[0].No != 1 {
		t.Fatalf("got %d windows: %+v", len(got), got)
	}
	if len(Windows(nil)) != 0 {
		t.Fatal("no chunks, no windows")
	}
}

func TestWindow_LinesOfALongParagraph(t *testing.T) {
	sentence := "Asha Rao moved to Zürich and worked on the billing system there. "
	w := window(strings.Repeat(sentence, 10)+"\nshort", "<!-- PAGE 2 -->\n"+strings.Repeat("é", maxLineChars))
	var got []string
	for _, l := range w.lines() {
		got = append(got, w.Passages[l.passage].Text[l.start:l.end])
	}
	if len(got) != 5 || got[0] != strings.Repeat(sentence, 4) || got[3] != "short" || got[4] != strings.Repeat("é", maxLineChars) {
		t.Fatalf("%d lines: %q", len(got), got)
	}
}

// fakeClient answers with each reply in turn and records what it was sent.
type fakeClient struct {
	replies []string
	errs    []error
	sent    [][]llm.Message
	opts    []llm.Options
}

func (f *fakeClient) Provider() llm.Provider { return llm.ProviderOpenAI }
func (f *fakeClient) ChatStream(context.Context, []llm.Message, llm.Options) (<-chan llm.StreamChunk, error) {
	return nil, errors.New("not used")
}
func (f *fakeClient) Chat(_ context.Context, m []llm.Message, o llm.Options) (string, error) {
	i := len(f.sent)
	f.sent, f.opts = append(f.sent, m), append(f.opts, o)
	var err error
	if i < len(f.errs) {
		err = f.errs[i]
	}
	if i < len(f.replies) {
		return f.replies[i], err
	}
	return "", err
}

func TestReader_PromptAndShapeFollowTheSchema(t *testing.T) {
	f := &fakeClient{replies: []string{`{"subject":"","entities":[],"facts":[]}`}}
	r := Reader{Client: f, Model: "m1", Schema: testSchema()}
	if _, err := r.Read(context.Background(), "asha.pdf", window("one", "two"), nil); err != nil {
		t.Fatal(err)
	}
	prompt := f.sent[0][0].Content + f.sent[0][1].Content
	for _, want := range []string{"- person (Person); details: email, phone", `- WORKED_AT: from person to company, read as "<from> worked at <to>"; details: title; has dates`, "about one person", "[1] one", "[2] two", "asha.pdf"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt misses %q:\n%s", want, prompt)
		}
	}
	shape := string(f.opts[0].JSONSchema.Schema)
	// Each type has only its own details; types without any share a shape.
	for _, want := range []string{
		`{"enum":["company","skill"],"type":"string"},"name":{"type":"string"},"details":{"type":"object","properties":{}`,
		`{"enum":["person"],"type":"string"},"name":{"type":"string"},"details":{"type":"object","properties":{"email":`,
		`{"enum":["HAS_SKILL","WORKED_AT"],"type":"string"}`,
	} {
		if !strings.Contains(shape, want) || f.opts[0].Model != "m1" {
			t.Errorf("no %s in shape %s", want, shape)
		}
	}
	// A model writes the fields in this order; an odd one spoils its answer.
	last := -1
	for _, field := range []string{"subject", "entities", "name", "facts", "from", "to", "dates", "start", "end", "line"} {
		at := strings.LastIndex(shape[:strings.LastIndex(shape, `"required":["from"`)], `"`+field+`":`)
		if field == "name" { // also used inside details
			at = strings.Index(shape, `"name":`)
		}
		if at <= last {
			t.Errorf("%s is out of order in %s", field, shape)
		}
		last = at
	}
}

func TestReader_AsksAgainWithoutAShapeWhenRefused(t *testing.T) {
	f := &fakeClient{errs: []error{&llm.GeminiError{HTTPStatus: 400}}, replies: []string{"", `{"entities":[],"facts":[]}`}}
	if _, err := (Reader{Client: f, Schema: testSchema()}).Read(context.Background(), "x", window("one"), nil); err != nil {
		t.Fatal(err)
	}
	if len(f.opts) != 2 || f.opts[1].JSONSchema != nil {
		t.Fatalf("calls: %+v", f.opts)
	}
}

func TestReader_ReadsHalvesWhenTheReplyIsCutOff(t *testing.T) {
	f := &fakeClient{replies: []string{`{"entities":[{"type":"com`,
		"```json\n" + `{"subject":"Asha Rao","entities":[{"type":"person","name":"Asha Rao","details":{"email":null}},{"type":"company","name":"Acme"}],"facts":[{"from":"Asha Rao","type":"WORKED_AT","to":"Acme","line":"1"}]}` + "\n```",
		`{"entities":[{"type":"skill","name":"Kafka"}],"facts":[{"from":"Asha Rao","type":"HAS_SKILL","to":"Kafka","line":[1]}]}`}}
	e, err := (Reader{Client: f, Schema: testSchema()}).Read(context.Background(), "x", window("Asha Rao at Acme", "uses Kafka"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 3 || len(e.Entities) != 3 || len(e.Facts) != 2 || e.Facts[1].ChunkID != "c2" {
		t.Fatalf("%d calls, got %+v", len(f.sent), e)
	}
	if !strings.Contains(f.sent[2][1].Content, `about the person "Asha Rao"`) {
		t.Fatal("the second half must be told who the document is about")
	}

	f = &fakeClient{replies: []string{"sorry"}}
	if _, err := (Reader{Client: f, Schema: testSchema()}).Read(context.Background(), "x", window("one"), nil); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("got %v", err)
	}
}

// Two people of one name in one reply, each with an own address, stay two.
// In a later part of the file the name alone is the first one.
func TestCombine_TwoPeopleWithOneName(t *testing.T) {
	person := func(email string) Entity {
		e := Entity{Type: "person", Name: "Rahul Sharma", ChunkIDs: []string{"c1"}}
		if email != "" {
			e.Attrs = map[string]string{"email": email}
		}
		return e
	}
	e := Combine(testSchema(), []Extraction{
		{Subject: -1, Entities: []Entity{person("a@example.com"), person("b@example.com")}},
		{Subject: -1, Entities: []Entity{person("")}},
		{Subject: -1, Entities: []Entity{person("work@example.com")}}, // a second address
	})
	if len(e.Entities) != 2 || e.Entities[0].Attrs["email"] != "a@example.com" || e.Entities[1].Attrs["email"] != "b@example.com" {
		t.Fatalf("got %+v", e.Entities)
	}
}

// A project has a title of its own; what someone built in a job does not.
func TestCheck_TitledThingsNeedATitle(t *testing.T) {
	s := testSchema()
	s.EntityTypes["project"] = EntityType{Label: "Project", Kind: KindProduct, SameName: SameNameOwn, Titled: true}
	for text, want := range map[string]bool{
		"Order Map | Go | 2023":                        true,
		"PROJECTS\n**Order Map**\nShows orders":        true,
		"1. Order map: shows orders":                   true,
		"- Order Map, a site for orders":               true,
		"• Order Map":                                  true,
		"Project: Order Map":                           true,
		"2023 - Order Map":                             true,
		"Built an order map on Kafka":                  false,
		"- Built the order map":                        false,
		"Engineer at Acme, order map":                  false,
		"Wrote a cross-order map":                      false,
		"- Built the order map\n\nProjects\nOrder Map": true,
	} {
		w := window(text)
		e := checkReply(s, w, modelReply{Entities: []replyEntity{{Type: "project", Name: "Order Map"}}}, nil)
		if (len(e.Entities) == 1) != want || (e.Dropped[dropNoTitle] == 1) == want {
			t.Errorf("%q: kept %v, dropped %v", text, e.Entities, e.Dropped)
		}
	}
}

// The technologies of a project are skills of its owner, kept or not.
func TestCheck_ListedDetailsAreConnectionsToo(t *testing.T) {
	s := testSchema()
	s.EntityTypes["project"] = EntityType{Label: "Project", Kind: KindProduct, SameName: SameNameOwn, Titled: true}
	s.RelationTypes["WORKED_ON"] = RelationType{Label: "worked on", From: []string{"person"}, To: []string{"project"}, Attrs: []string{"tools", "summary"}, Lists: map[string]string{"tools": "HAS_SKILL"}}
	skills := func(e Extraction) (out []string) {
		for _, f := range e.Facts {
			if f.Type == "HAS_SKILL" {
				out = append(out, e.Entities[f.To].Name)
			}
		}
		return out
	}
	reply := modelReply{Subject: "Asha Rao", Entities: []replyEntity{{Type: "person", Name: "Asha Rao"}, {Type: "project", Name: "Order Map"}},
		Facts: []replyFact{{From: "Asha Rao", Type: "WORKED_ON", To: "Order Map", Line: 2, Attrs: replyDetails{"tools": "Go, React and Cobol", "summary": "shows orders"}}}}
	e := checkReply(s, window("Asha Rao\nOrder Map: shows orders\nIn Go, with a React page"), reply, nil)
	if got := e.Facts[0].Attrs; got["tools"] != "Go, React" || got["summary"] != "shows orders" {
		t.Errorf("details %v", got)
	}
	if got := skills(e); !slices.Equal(got, []string{"Go", "React"}) {
		t.Errorf("skills %v", got)
	}
	e = checkReply(s, window("Asha Rao\nBuilt the order map in Go"), reply, nil)
	if got := skills(e); len(e.Facts) != 1 || !slices.Equal(got, []string{"Go"}) {
		t.Errorf("without the project: %v, %+v", got, e.Facts)
	}
}
