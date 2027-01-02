package graph

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/evaldata"
)

// searchWorld is a section of resumes and one of papers, in Postgres and Neo4j.
type searchWorld struct {
	*world
	resumes, papers Section
	searcher        *Searcher
	sync            *Syncer
	near            *fakePassages
}

type fakePassages struct{ hits []PassageHit }

func (f *fakePassages) FindPassages(context.Context, string, []string, int) ([]PassageHit, error) {
	return f.hits, nil
}

func newSearchWorld(t *testing.T) *searchWorld {
	n := graphDatabase(t)
	w := &searchWorld{world: newWorld(t), near: &fakePassages{}}
	w.resumes = w.world.resumes(nil)
	w.add(w.resumes, "Asha Rao", "asha@example.com", "Acme Pvt. Ltd.: 2020-01 to 2023-06", "#Java", "#Kafka", "#AWS")
	w.add(w.resumes, "Ben Cole", "ben@example.com", "ACME: 2022-03 to present", "#Java", "#Apache Kafka")
	w.add(w.resumes, "Cara Diaz", "cara@example.com", "Acme: 2023-09 to present", "#JavaScript", "#Kubernetes")

	tpl, _ := TemplateByID("research")
	w.papers = Section{ID: uuid.NewString(), UserID: "u1", Name: "Papers", Template: "research", Schema: tpl.Schema, LinkAcross: true}
	w.must(w.store.CreateSection(w.ctx, w.papers))
	paper := func(title, author, institution string, topics ...string) {
		e := Extraction{Subject: 0, Entities: []Entity{{Type: "paper", Name: title}, {Type: "author", Name: author}, {Type: "institution", Name: institution}}}
		fact := func(from, to int, typ string) {
			e.Facts = append(e.Facts, Fact{From: from, To: to, Type: typ, ChunkID: "c", Quote: "…", Confidence: 0.9})
		}
		fact(1, 0, "AUTHORED")
		fact(1, 2, "AFFILIATED_WITH")
		for _, topic := range topics {
			e.Entities = append(e.Entities, Entity{Type: "concept", Name: topic})
			fact(0, len(e.Entities)-1, "ABOUT")
		}
		w.save(w.papers, w.document(w.papers, title), e, nil)
	}
	paper("Depot Routing", "Lin Wu", "Acme", "Vehicle Routing", "Machine Learning")
	paper("Truck Routes", "Omar Aziz", "Harbour College", "Vehicle Routing")
	paper("Pruning Nets", "Hana Sato", "Harbour College", "Machine Learning")
	paper("Small Nets", "Ivo Petrov", "Harbour College", "Machine Learning")

	w.sync = NewSyncer(w.store, n)
	w.must(w.sync.Sync(w.ctx))
	w.searcher = NewSearcher(w.store, w.sync, w.near)
	return w
}

// search asks with the model's reply ("" for no model) in the sections.
func (w *searchWorld) search(question, reply string, sections ...Section) Answer {
	w.t.Helper()
	q := Question{Text: question, Sections: ids(sections), Allowed: []string{w.resumes.ID, w.papers.ID}}
	if reply != "" {
		q.Client = &fakeClient{replies: []string{reply}}
	}
	a, err := w.searcher.Search(w.ctx, q)
	w.must(err)
	return a
}

// results words an answer as "Asha Rao 2/3 -AWS".
func results(a Answer) string {
	var out []string
	for _, r := range a.Results {
		s := r.Entity.Name
		if r.Wanted > 0 {
			s += fmt.Sprintf(" %d/%d", r.Matched, r.Wanted)
		}
		for _, m := range r.Missing {
			s += " -" + m
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

const javaKafkaAWS = `{"action":"find","type":"person","names":[{"connection":"person knows NAME","name":"Java","now":false},
	{"connection":"person knows NAME","name":"Kafka","now":false},{"connection":"person knows NAME","name":"AWS","now":false}],"same_time":false,"not_used":[]}`

func TestSearch_DevelopersBySkills(t *testing.T) {
	w := newSearchWorld(t)
	const question = "Java developers with Kafka and AWS"
	a := w.search(question, javaKafkaAWS, w.resumes)
	w.want("ranked", results(a), "Asha Rao 3/3, Ben Cole 2/3 -AWS")
	if why := a.Results[0].Why; len(why) != 3 || why[1].Label != "knows" || why[1].Sources[0].Quote == "" || why[1].Sources[0].FileName == "" {
		t.Fatalf("no proof: %+v", why)
	}
	// Without a model the known names in the question give the same.
	b := w.search(question, "", w.resumes)
	w.want("without a model", results(b), "Asha Rao 3/3, Ben Cole 2/3 -AWS")
	if !a.ByModel || b.ByModel {
		t.Fatal("says wrongly who read the question")
	}
	// An edited form needs no model and no text.
	f := a.Form
	f.Conditions = f.Conditions[:2]
	c, err := w.searcher.Search(w.ctx, Question{Form: &f, Sections: []string{w.resumes.ID}})
	w.must(err)
	w.want("edited", results(c), "Asha Rao 2/2, Ben Cole 2/2")
}

func TestSearch_TextDecidesBetweenEquals(t *testing.T) {
	w := newSearchWorld(t)
	var doc string
	w.must(w.store.db.Get(&doc, `SELECT id FROM documents WHERE title = 'Ben Cole'`))
	w.near.hits = []PassageHit{{DocumentID: doc, ChunkID: "c1"}}
	a := w.search("Java and Kafka", strings.Replace(javaKafkaAWS, `,{"connection":"person knows NAME","name":"AWS","now":false}`, "", 1), w.resumes)
	w.want("closest text first", results(a), "Ben Cole 2/2, Asha Rao 2/2")
	a = w.search("who handled large payments", `{"action":"find","type":"person","names":[],"not_used":["handled large payments"]}`, w.resumes)
	if !strings.HasPrefix(results(a), "Ben Cole, ") || !slices.Equal(a.NotUsed, []string{"handled large payments"}) {
		t.Fatalf("got %s, not used %v", results(a), a.NotUsed)
	}
}

func TestSearch_WhoWorkedTogether(t *testing.T) {
	w := newSearchWorld(t)
	a := w.search("Who worked with Asha Rao at the same time?", `{"action":"together","type":"person","names":[{"name":"Asha Rao","connection":"person worked at NAME"}],"same_time":true}`, w.resumes)
	w.want("together", results(a), "Ben Cole")
	if why := a.Results[0].Why[0]; why.Entity == nil || why.Label != "worked at" || len(why.Sources) != 2 {
		t.Fatalf("why: %+v", why)
	}
	a = w.search("Who was with Asha", `{"action":"together","names":[{"name":"Asha","connection":"any"}],"same_time":false}`, w.resumes)
	w.want("any time, by first name", results(a), "Ben Cole, Cara Diaz")
	if a.Form.Connection != "WORKED_AT" || a.Form.About[0].Known != "Asha Rao" {
		t.Fatalf("form %+v", a.Form)
	}
}

func TestSearch_ResearchersOnSimilarTopics(t *testing.T) {
	w := newSearchWorld(t)
	a := w.search("Who works on topics similar to Lin Wu?", `{"action":"similar","names":[{"name":"Lin Wu"}]}`, w.papers)
	w.want("similar", results(a), "Omar Aziz, Hana Sato, Ivo Petrov")
}

func TestSearch_HowTwoAreConnected(t *testing.T) {
	w := newSearchWorld(t)
	q := `{"action":"path","names":[{"name":"Ben Cole"},{"name":"Lin Wu"}]}`
	a := w.search("How are Ben Cole and Lin Wu connected?", q, w.resumes, w.papers)
	if len(a.Paths) == 0 || len(a.Paths[0]) != 2 {
		t.Fatalf("paths %+v", a.Paths)
	}
	var steps []string
	for _, s := range a.Paths[0] {
		steps = append(steps, s.From.Name+" "+s.Label+" "+s.To.Name)
	}
	if !strings.HasPrefix(steps[0], "Ben Cole worked at ") || !strings.HasPrefix(steps[1], "Lin Wu is affiliated with ") {
		t.Fatalf("steps %q", steps)
	}
	// Lin Wu is not in the resumes: the name is unknown there, not hinted at.
	a = w.search("How are Ben Cole and Lin Wu connected?", q, w.resumes)
	if len(a.Paths) != 0 || !slices.Equal(a.Unknown, []string{"Lin Wu"}) {
		t.Fatalf("paths %v, unknown %v", a.Paths, a.Unknown)
	}
}

func TestSearch_WhatConnectsMySections(t *testing.T) {
	w := newSearchWorld(t)
	a := w.search("What connects my sections?", `{"action":"shared"}`, w.resumes)
	if len(a.Results) != 1 || len(a.Results[0].Entity.Sections) != 2 {
		t.Fatalf("got %+v", a.Results)
	}
}

func TestSearch_NamesAreMatchedToKnownThings(t *testing.T) {
	w := newSearchWorld(t)
	link := func(name string, types ...string) string {
		secs := []string{w.resumes.ID}
		sections, err := w.store.schemas(w.ctx, secs)
		w.must(err)
		n, err := w.store.link(w.ctx, vocabularyOf(sections), sections, secs, name, types)
		w.must(err)
		return fmt.Sprintf("%s %d", n.Known, len(n.IDs))
	}
	for name, want := range map[string]string{
		"Amazon Web Services": "AWS 1", "aws": "AWS 1", "k8s": "Kubernetes 1", "Kubernets": "Kubernetes 1", "java": "Java 1", "COBOL": " 0", "%": " 0",
	} {
		w.want(name, link(name, "skill"), want)
	}
	w.want("a part of a name", link("Cole", "person"), "Ben Cole 1")
	w.want("of another type", link("Kafka", "company"), " 0")
}

func TestSearch_AnUnknownNameIsLookedForInTheText(t *testing.T) {
	w := newSearchWorld(t)
	var doc string
	w.must(w.store.db.Get(&doc, `SELECT id FROM documents WHERE title = 'Cara Diaz'`))
	for i, text := range []string{"Cara Diaz\nRan the Flink jobs of two teams", "Flinkster bikes"} {
		_, err := w.store.db.Exec(`INSERT INTO chunks (id, document_id, knowledge_base_id, content, chunk_index) VALUES ($1, $2, $3, $4, $5)`, uuid.NewString(), doc, w.resumes.ID, text, i)
		w.must(err)
	}
	a := w.search("who knows Flink", `{"action":"find","type":"person","names":[{"connection":"person knows NAME","name":"Flink"}]}`, w.resumes)
	w.want("in the text", results(a), "Cara Diaz 1/1")
	why := a.Results[0].Why[0]
	if !why.InText || why.Sources[0].Quote != "Ran the Flink jobs of two teams" || !slices.Equal(a.Unknown, []string{"Flink"}) {
		t.Fatalf("why %+v, unknown %v", why, a.Unknown)
	}
}

func TestSearch_WrongConnectionsAndOtherSectionsAreLeftOut(t *testing.T) {
	w := newSearchWorld(t)
	page := w.page(w.entity("person", "Asha", w.resumes).ID, w.resumes)
	for _, g := range page.Groups {
		for _, item := range g.Items {
			if item.Entity.Name == "AWS" {
				w.must(w.store.Correct(w.ctx, item.Sources[0].FactID, []string{w.resumes.ID}, ActionHide))
			}
		}
	}
	// The graph database does not know it yet; the answer does.
	w.want("after Wrong", results(w.search("Java Kafka AWS", javaKafkaAWS, w.resumes)), "Asha Rao 2/3 -AWS, Ben Cole 2/3 -AWS")
	a := w.search("Java Kafka AWS", javaKafkaAWS, w.papers)
	w.want("in a section without them", results(a), "")

	// A chosen id of someone else's section is not used.
	other := w.section("u2", "Other", testSchema(), true)
	w.add(other, "Zoe", "z@example.com", "#Erlang")
	f := Form{Action: ActionFind, Type: "person", Conditions: []Condition{{Connection: "HAS_SKILL", Named: Named{Name: "Erlang", IDs: []string{w.entity("skill", "Erlang", other).ID}}}}}
	a, err := w.searcher.Search(w.ctx, Question{Form: &f, Sections: []string{w.resumes.ID}})
	w.must(err)
	if len(a.Results) != 0 || a.Form.Conditions[0].Known != "" || len(a.Form.Conditions[0].IDs) != 0 {
		t.Fatalf("leaked %+v", a)
	}
}

func TestSearch_SaysWhenFilesAreNotThereYet(t *testing.T) {
	w := newSearchWorld(t)
	w.add(w.resumes, "Dana Ek", "dana@example.com", "#Java")
	if a := w.search("Java", "", w.resumes); a.Waiting != 1 || strings.Contains(results(a), "Dana") {
		t.Fatalf("waiting %d, got %s", a.Waiting, results(a))
	}
	w.must(w.sync.Sync(w.ctx))
	if a := w.search("Java", "", w.resumes); a.Waiting != 0 || !strings.Contains(results(a), "Dana") {
		t.Fatalf("waiting %d, got %s", a.Waiting, results(a))
	}
}

func TestSearch_OfflineAndEmpty(t *testing.T) {
	s := NewSearcher(nil, nil, nil)
	if _, err := s.Search(context.Background(), Question{Text: "Java"}); !errors.Is(err, ErrSearchOffline) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.Search(context.Background(), Question{Text: " ?! "}); !errors.Is(err, ErrEmptyQuestion) {
		t.Fatalf("got %v", err)
	}
}

func TestSearch_KnownNamesCorrectTheModel(t *testing.T) {
	w := newSearchWorld(t)
	// Java was skipped, and Acme was taken for a person who worked somewhere.
	a := w.search("Acme people who know Java and Kafka", `{"action":"find","type":"company","names":[{"name":"Acme","connection":"NAME worked at company"},{"name":"Kafka","connection":"any"}]}`, w.resumes)
	w.want("corrected", results(a), "Asha Rao 3/3, Ben Cole 3/3, Cara Diaz 1/3 -Apache Kafka -Java")
	w.want("form", a.Form.String(), "find person: HAS_SKILL Java, WORKED_AT Acme, any Kafka")
	a = w.search("partners of Acme", `{"action":"shared","names":[{"name":"Acme","connection":"any"}]}`, w.resumes)
	w.want("not what sections share", a.Form.Action, ActionFind)
}

func TestSearch_TheClosestByTextWhenNothingFits(t *testing.T) {
	w := newSearchWorld(t)
	var doc string
	w.must(w.store.db.Get(&doc, `SELECT id FROM documents WHERE title = 'Ben Cole'`))
	w.near.hits = []PassageHit{{DocumentID: doc, ChunkID: "c1"}}
	a := w.search("who knows Fortran", `{"action":"find","type":"person","names":[{"name":"Fortran","connection":"person knows NAME"}]}`, w.resumes)
	if w.want("closest", results(a), "Ben Cole 0/1 -Fortran"); !a.Closest {
		t.Fatal("does not say that nothing fits")
	}
}

func TestQuestions_ExpectedFormsAreValid(t *testing.T) {
	sets, err := evaldata.LoadQuestions()
	if err != nil || len(sets) == 0 {
		t.Fatal(err)
	}
	for _, set := range sets {
		tpl, ok := TemplateByID(set.Template)
		if !ok {
			t.Fatalf("no template %q", set.Template)
		}
		for _, q := range set.Questions {
			for _, w := range strings.Fields(q[1]) {
				if id := strings.TrimSuffix(w, backwards); id == strings.ToUpper(id) && strings.Contains(id, "_") {
					if _, ok := tpl.Schema.RelationTypes[id]; !ok {
						t.Errorf("%q: no connection %s", q[0], id)
					}
				}
			}
		}
	}
}

func TestFormOf_KeepsOnlyWhatTheQuestionSays(t *testing.T) {
	tpl, _ := TemplateByID("resume")
	v := vocabularyOf(map[string]Section{"s": {Schema: tpl.Schema}})
	var reply questionReply
	reply.Action, reply.Type, reply.NotUsed = "find", "company", []string{"5 years", "in Paris"}
	add := func(connection, name string) {
		reply.Names = append(reply.Names, questionName{Name: name, Connection: connection})
	}
	add("WORKED_AT", "Asha") // written from the wrong side
	add("HAS_SKILL", "Java") // a company knows no skill
	add("HAS_SKILL", "Kafka")
	f, notUsed := v.formOf(reply, "Companies where Asha worked 5 years with Java")
	var got []string
	for _, c := range f.Conditions {
		got = append(got, fmt.Sprintf("%s|%s|%v|%s", c.Name, c.Connection, c.Inverse, c.Label))
	}
	if !slices.Equal(got, []string{"Asha|WORKED_AT|true|people who worked here", "Java||false|connected to"}) || !slices.Equal(notUsed, []string{"5 years"}) {
		t.Fatalf("got %q, not used %v", got, notUsed)
	}
}

func TestSearch_EveryoneWhoWorkedTogether(t *testing.T) {
	w := newSearchWorld(t)
	pairs := func(a Answer) string {
		var out []string
		for _, r := range a.Results {
			if r.With == nil {
				t.Fatalf("no pair: %+v", r)
			}
			out = append(out, r.Entity.Name+" + "+r.With.Name)
		}
		return strings.Join(out, ", ")
	}
	a := w.search("which candidates worked together and for how much duration", `{"action":"together","type":"person","names":[],"connection":"person worked at NAME","same_time":true}`, w.resumes)
	w.want("longest first", pairs(a), "Ben Cole + Cara Diaz, Asha Rao + Ben Cole")
	if s := a.Results[0].Why[0].Sources; len(s) != 2 || s[0].Subject == s[1].Subject || s[0].Subject == "" {
		t.Fatalf("whose dates: %+v", s)
	}
	// "someone" is not a name, and the connection is the one used most.
	a = w.search("who worked with someone at the same time", `{"action":"together","names":[{"name":"someone","connection":"any"}],"connection":"any","same_time":true}`, w.resumes)
	w.want("with someone", pairs(a), "Ben Cole + Cara Diaz, Asha Rao + Ben Cole")
	a = w.search("who worked with someone at the same time", `{"action":"find","type":"person","names":[],"same_time":true}`, w.resumes)
	w.want("a wrong action", pairs(a), "Ben Cole + Cara Diaz, Asha Rao + Ben Cole")
	f := a.Form
	f.SameTime = false
	b, err := w.searcher.Search(w.ctx, Question{Form: &f, Sections: []string{w.resumes.ID}})
	w.must(err)
	w.want("at any time", pairs(b), "Ben Cole + Cara Diaz, Asha Rao + Ben Cole, Asha Rao + Cara Diaz")
	// A name that is not known is not "anyone".
	a = w.search("who worked with Zork", `{"action":"together","names":[{"name":"Zork","connection":"any"}],"connection":"any"}`, w.resumes)
	w.want("unknown", pairs(a), "")
}
