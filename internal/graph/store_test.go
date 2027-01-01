package graph

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/testdb"
)

// world is a store with sections of one or more users.
type world struct {
	t     *testing.T
	store *Store
	ctx   context.Context
}

func newWorld(t *testing.T) *world {
	return &world{t: t, store: NewStore(testdb.New(t)), ctx: context.Background()}
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) section(user, name string, schema Schema, linkAcross bool) Section {
	w.t.Helper()
	sec := Section{ID: uuid.NewString(), UserID: user, Name: name, Template: TemplateCustom, Schema: schema, LinkAcross: linkAcross}
	w.must(w.store.CreateSection(w.ctx, sec))
	got, err := w.store.SectionByID(w.ctx, sec.ID)
	w.must(err)
	return got
}

func (w *world) document(sec Section, title string) string {
	w.t.Helper()
	id := uuid.NewString()
	_, err := w.store.db.Exec(`
		INSERT INTO documents (id, knowledge_base_id, user_id, title, file_name, file_type, file_size, status)
		VALUES ($1, $2, $3, $4, $4, 'pdf', 1, 'ready')`, id, sec.ID, sec.UserID, title)
	w.must(err)
	return id
}

func (w *world) save(sec Section, doc string, e Extraction, decisions map[string]Decision) SaveResult {
	w.t.Helper()
	res, err := w.store.SaveDocument(w.ctx, sec, doc, e, decisions)
	w.must(err)
	return res
}

// add saves a new document about a person.
func (w *world) add(sec Section, title, email string, links ...string) string {
	w.t.Helper()
	doc := w.document(sec, title)
	w.save(sec, doc, about(title, email, links...), nil)
	return doc
}

// about is what a file says about a person: links are "Acme: 2020-01 to
// 2023-06" for a job, "#Kafka" for a skill and "+Chess site" for a project.
func about(name, email string, links ...string) Extraction {
	e := Extraction{Subject: 0, Entities: []Entity{{Type: "person", Name: name, ChunkIDs: []string{"c1"}}}}
	if email != "" {
		e.Entities[0].Attrs = map[string]string{"email": email}
	}
	for _, l := range links {
		typ, relation := "company", "WORKED_AT"
		name, dates, _ := strings.Cut(l, ": ")
		if skill, ok := strings.CutPrefix(name, "#"); ok {
			typ, relation, name = "skill", "HAS_SKILL", skill
		} else if project, ok := strings.CutPrefix(name, "+"); ok {
			typ, relation, name = "project", "WORKED_ON", project
		}
		e.Entities = append(e.Entities, Entity{Type: typ, Name: name, ChunkIDs: []string{"c1"}})
		e.Facts = append(e.Facts, Fact{From: 0, To: len(e.Entities) - 1, Type: relation, Dates: dates, Period: answerPeriod(dates), ChunkID: "c1", Page: 1, Quote: "… " + name, Confidence: confidenceOne})
	}
	return e
}

// list returns "name (files)" of the sections' entities of a type.
func (w *world) list(typ string, sections ...Section) string {
	w.t.Helper()
	rows, total, err := w.store.ListEntities(w.ctx, ids(sections), EntityFilter{Type: typ, Limit: 100})
	w.must(err)
	if total != len(rows) {
		w.t.Fatalf("total %d of %d rows", total, len(rows))
	}
	var out []string
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%s (%d)", r.Name, r.Files))
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func (w *world) entity(typ, name string, sections ...Section) EntitySummary {
	w.t.Helper()
	rows, _, err := w.store.ListEntities(w.ctx, ids(sections), EntityFilter{Type: typ, Name: name, Limit: 10})
	w.must(err)
	if len(rows) != 1 {
		w.t.Fatalf("want one %s %q, got %+v", typ, name, rows)
	}
	return rows[0]
}

func (w *world) page(id string, sections ...Section) EntityPage {
	w.t.Helper()
	p, err := w.store.Entity(w.ctx, id, ids(sections))
	w.must(err)
	return p
}

func (w *world) reviews(sections ...Section) []Review {
	w.t.Helper()
	out, err := w.store.Reviews(w.ctx, ids(sections), "")
	w.must(err)
	return out
}

func ids(sections []Section) []string {
	out := []string{}
	for _, s := range sections {
		out = append(out, s.ID)
	}
	return out
}

func (w *world) want(what, got, want string) {
	w.t.Helper()
	if got != want {
		w.t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

func (w *world) count(table string) int {
	w.t.Helper()
	var n int
	w.must(w.store.db.Get(&n, `SELECT count(*) FROM `+table))
	return n
}

func TestSave_ResumeBecomesAPageWithSources(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "asha@example.com", "Acme Pvt. Ltd.: 2020-01 to 2023-06", "#Kafka")
	w.add(sec, "Ben Cole", "ben@example.com", "ACME: 2022-03 to present")

	w.want("people", w.list("person", sec), "Asha Rao (1), Ben Cole (1)")
	w.want("companies", w.list("company", sec), "ACME (2)")

	acme := w.page(w.entity("company", "acme", sec).ID, sec)
	if len(acme.Groups) != 1 || !acme.Groups[0].Inverse || acme.Groups[0].Total != 2 {
		t.Fatalf("groups %+v", acme.Groups)
	}
	first, second := acme.Groups[0].Items[0], acme.Groups[0].Items[1]
	if first.Entity.Name != "Ben Cole" || first.Sources[0].To != "" || first.Sources[0].From != "2022-03-01" {
		t.Fatalf("who still works there comes first: %+v", first)
	}
	if s := second.Sources[0]; s.From != "2020-01-01" || !strings.HasPrefix(s.To, "2023-06") || s.Quote != "… Acme Pvt. Ltd." || s.Page != 1 || s.FileName != "Asha Rao" {
		t.Fatalf("source %+v", s)
	}
	if !slices.Equal(acme.Aliases, []string{"Acme Pvt. Ltd."}) || acme.Places[0].Files != 2 {
		t.Fatalf("page %+v", acme)
	}

	states, err := w.store.FileStates(w.ctx, sec.ID)
	w.must(err)
	for _, s := range states {
		if s.Subject == nil || s.Entities < 2 || s.InGraph || s.Outdated {
			t.Fatalf("state %+v", s)
		}
	}
	list, err := w.store.ListSections(w.ctx, []string{sec.ID}, []string{sec.ID})
	w.must(err)
	if list[0].Files != 2 || list[0].Counts["person"] != 2 || list[0].Counts["company"] != 1 {
		t.Fatalf("section %+v", list[0])
	}
}

func TestSave_SameEmailIsTheSamePerson(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "asha@example.com", "Acme")
	w.add(sec, "ASHA R. RAO", "Asha@Example.com", "Globex")
	w.want("people", w.list("person", sec), "ASHA R. RAO (2)")
	if r := w.reviews(sec); len(r) != 0 {
		t.Fatalf("nothing to ask: %+v", r)
	}
}

// An agency puts its own address on every resume.
func TestSave_SameEmailWithOtherNamesIsAsked(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "cv@agency.example", "Acme")
	w.add(sec, "Ben Cole", "cv@agency.example", "Globex")
	w.want("people", w.list("person", sec), "Asha Rao (1), Ben Cole (1)")
	r := w.reviews(sec)
	if len(r) != 1 || r[0].Reasons[0] != "Same email, different names" {
		t.Fatalf("reviews %+v", r)
	}
}

func TestSave_PeopleNeverMergeByNameAlone(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Rahul Sharma", "r1@example.com", "Infosys: 2018 to 2020")
	w.add(sec, "Rahul Sharma", "r2@example.com", "Infosys: 2018 to 2020")
	w.want("people", w.list("person", sec), "Rahul Sharma (1), Rahul Sharma (1)")
	r := w.reviews(sec)
	if len(r) != 1 || r[0].Status != "open" || r[0].A.Name != "Rahul Sharma" || len(r[0].B.Facts) != 1 || len(r[0].A.Files) != 1 {
		t.Fatalf("reviews %+v", r)
	}
	if r[0].A.Details["email"][0] == r[0].B.Details["email"][0] {
		t.Fatal("each side shows its own details")
	}
}

func TestSave_SharedSetsNeedASharedConnection(t *testing.T) {
	schema := testSchema()
	author := schema.EntityTypes["person"]
	author.SameName = SameNameShared
	schema.EntityTypes["person"] = author
	w := newWorld(t)
	sec := w.section("u1", "Papers", schema, true)
	w.add(sec, "Lin Wu", "", "Nova Labs", "#Transformers")
	w.add(sec, "Lin Wu", "", "Nova Labs Inc.")
	w.add(sec, "Lin Wu", "", "#Transformers") // a topic is not enough
	w.want("authors", w.list("person", sec), "Lin Wu (1), Lin Wu (2)")
	if r := w.reviews(sec); len(r) != 1 || r[0].Reasons[0] != "Same name" {
		t.Fatalf("reviews %+v", r)
	}

	// Two papers with the same co-author.
	pair := func(a, b string) Extraction {
		return Extraction{Subject: -1, Entities: []Entity{{Type: "person", Name: a}, {Type: "person", Name: b}}}
	}
	w.save(sec, w.document(sec, "p1"), pair("Maya Iyer", "Tom Berg"), nil)
	w.save(sec, w.document(sec, "p2"), pair("Maya Iyer", "Tom Berg"), nil)
	if got := w.list("person", sec); !strings.Contains(got, "Maya Iyer (2), Tom Berg (2)") {
		t.Fatalf("co-authors: %s", got)
	}
}

func TestSave_OneEntityAcrossSectionsButNotAcrossUsers(t *testing.T) {
	w := newWorld(t)
	resumes := w.section("u1", "Resumes", testSchema(), true)
	partner := testSchema()
	partner.EntityTypes["partner"] = EntityType{Label: "Partner", Kind: KindOrganization, SameName: SameNameMerge}
	partner.RelationTypes["WORKED_AT"] = RelationType{Label: "represents", From: []string{"person"}, To: []string{"partner"}}
	companies := w.section("u1", "Partners", partner, true)
	apart := w.section("u1", "Private", testSchema(), false)
	other := w.section("u2", "Theirs", testSchema(), true)

	w.add(resumes, "Asha Rao", "asha@example.com", "Acme Pvt. Ltd.")
	e := about("Ben Cole", "", "ACME")
	e.Entities[1].Type = "partner"
	w.save(companies, w.document(companies, "report"), e, nil)
	w.add(apart, "Cara Diaz", "", "Acme")
	w.add(other, "Dev Patel", "", "Acme")

	all := []Section{resumes, companies}
	rows, _, err := w.store.ListEntities(w.ctx, ids(all), EntityFilter{Across: true, Limit: 10})
	w.must(err)
	if len(rows) != 1 || rows[0].Files != 2 || len(rows[0].Sections) != 2 {
		t.Fatalf("shared: %+v", rows)
	}
	page := w.page(rows[0].ID, all...)
	if len(page.Places) != 2 || len(page.Groups) != 2 {
		t.Fatalf("page %+v", page)
	}
	// Seen from one section only that section's name, files and facts show.
	page = w.page(rows[0].ID, resumes)
	if page.Name != "Acme Pvt. Ltd." || page.Files != 1 || len(page.Aliases) != 0 || len(page.Places) != 1 || len(page.Groups) != 1 {
		t.Fatalf("narrowed page %+v", page)
	}
	for _, sec := range []Section{apart, other} {
		if _, err := w.store.Entity(w.ctx, rows[0].ID, []string{sec.ID}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s must not see it: %v", sec.Name, err)
		}
		w.want(sec.Name, w.list("company", sec), "Acme (1)")
	}
}

func TestReviews_SameThenUndo(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Rahul Sharma", "r1@example.com", "Infosys")
	second := w.add(sec, "Rahul Sharma", "r2@example.com", "Wipro")
	open := w.reviews(sec)[0]

	// Someone else cannot answer it, and a part of the sections is not enough.
	if err := w.store.Answer(w.ctx, open.ID, []string{"elsewhere"}, AnswerSame); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	w.must(w.store.Answer(w.ctx, open.ID, []string{sec.ID}, AnswerSame))
	w.want("joined", w.list("person", sec), "Rahul Sharma (2)")
	if err := w.store.Answer(w.ctx, open.ID, []string{sec.ID}, AnswerSame); !errors.Is(err, ErrDecided) {
		t.Fatalf("answered twice: %v", err)
	}
	merged := w.reviews(sec)
	if len(merged) != 1 || merged[0].Status != "merged" || merged[0].DecidedBy != "user" || merged[0].A.Details["email"][0] == merged[0].B.Details["email"][0] {
		t.Fatalf("reviews %+v", merged)
	}

	// Reading the file again keeps the user's answer.
	w.save(sec, second, about("Rahul Sharma", "r2@example.com", "Wipro", "#Go"), nil)
	w.want("after reading again", w.list("person", sec), "Rahul Sharma (2)")
	// A new file with the second address belongs to the joined person.
	w.add(sec, "Rahul Sharma", "r2@example.com", "Wipro")
	w.want("third file", w.list("person", sec), "Rahul Sharma (3)")

	w.must(w.store.Undo(w.ctx, open.ID, []string{sec.ID}))
	w.want("apart", w.list("person", sec), "Rahul Sharma (1), Rahul Sharma (2)")
	if r := w.reviews(sec); len(r) != 1 || r[0].Status != "apart" {
		t.Fatalf("not asked again: %+v", r)
	}
	w.save(sec, second, about("Rahul Sharma", "r2@example.com", "Wipro"), nil)
	w.want("still apart", w.list("person", sec), "Rahul Sharma (1), Rahul Sharma (2)")
}

// A question between two sections counts in both, however it is asked for.
// "CloudKeeper India Private Limited" and "Cloudkeeper", "AWS" and "amazon web service".
func TestMerge_ByTheUser(t *testing.T) {
	w := newWorld(t)
	sec, other := w.section("u1", "Resumes", testSchema(), true), w.section("u1", "Partners", testSchema(), true)
	apart := w.section("u1", "Private", testSchema(), false)
	all := []string{sec.ID, other.ID, apart.ID}
	w.add(sec, "Asha Rao", "a@example.com", "Cloudkeeper", "#AWS")
	w.add(sec, "Ben Cole", "b@example.com", "Cloudkeeper")
	second := w.add(other, "Cara Diaz", "c@example.com", "CloudKeeper India Private Limited", "#amazon web service")
	w.add(apart, "Dev Shah", "d@example.com", "Cloudkeeper")
	id := func(typ, name string, in ...Section) string { return w.entity(typ, name, in...).ID }
	short, long := id("company", "Cloudkeeper", sec), id("company", "CloudKeeper India", other)
	aws, amazon := id("skill", "AWS", sec), id("skill", "amazon", other)

	list, _, err := w.store.ListEntities(w.ctx, all, EntityFilter{MergeWith: short, Limit: 10})
	w.must(err)
	if len(list) != 1 || list[0].ID != long {
		t.Fatalf("offered to merge: %+v", list)
	}
	for name, tc := range map[string]struct {
		ids      []string
		sections []string
		want     error
	}{
		"another user":       {[]string{short, long}, []string{"elsewhere"}, ErrNotFound},
		"a part not visible": {[]string{short, long}, []string{sec.ID}, ErrNotFound},
		"two kinds":          {[]string{short, aws}, all, ErrCannotMerge},
		"kept apart":         {[]string{short, id("company", "Cloudkeeper", apart)}, all, ErrCannotMerge},
		"gone":               {[]string{short, "gone"}, all, ErrDecided},
	} {
		if err := w.store.Merge(w.ctx, tc.ids, "", tc.sections); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	// The name is the user's choice, though most files write the other one.
	w.must(w.store.Merge(w.ctx, []string{short, long}, "CloudKeeper India Private Limited", all))
	w.must(w.store.Merge(w.ctx, []string{aws, amazon}, "AWS", all))
	w.want("companies", w.list("company", sec, other), "CloudKeeper India Private Limited (3)")
	w.want("skills", w.list("skill", sec, other), "AWS (2)")
	// Everything connected to them says the chosen name too.
	for who, sections := range map[string][]Section{"Ben": {sec, other}, "Cara": {sec, other}} {
		if got := w.entity("person", who, sections...).Related; !slices.Contains(got, "CloudKeeper India Private Limited") {
			t.Errorf("%s is connected to %v", who, got)
		}
	}
	if got := w.entity("person", "Cara", sec, other).Related; !slices.Contains(got, "AWS") {
		t.Errorf("Cara is connected to %v", got)
	}
	// Seen from a section whose files never use that name, it is not shown.
	w.want("in one section", w.list("company", sec), "Cloudkeeper (2)")

	// New files, and one read again, find the same one under every name.
	w.add(sec, "Elena Petrova", "e@example.com", "CLOUDKEEPER", "#Amazon Web Service")
	w.add(sec, "Farid Haddad", "f@example.com", "Cloudkeeper India Pvt. Ltd.", "#aws")
	w.save(other, second, about("Cara Diaz", "c@example.com", "CloudKeeper India Private Limited", "#amazon web service"), nil)
	w.want("companies later", w.list("company", sec, other), "CloudKeeper India Private Limited (5)")
	w.want("skills later", w.list("skill", sec, other), "AWS (4)")

	for _, r := range w.reviews(sec, other) {
		if r.Status == "merged" {
			w.must(w.store.Undo(w.ctx, r.ID, all))
		}
	}
	w.want("companies after undo", w.list("company", sec, other), "CloudKeeper India Private Limited (1), Cloudkeeper (4)")
	w.want("skills after undo", w.list("skill", sec, other), "AWS (3), amazon web service (1)")
}

func TestListEntities_NamesWhatTheyConnectTo(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "a@example.com", "#Kafka", "Globex: 2015 to 2019", "Acme: 2020 to present", "Initech: 2012 to 2014")
	asha := w.entity("person", "Asha", sec)
	if !slices.Equal(asha.Related, []string{"Acme", "Globex", "Initech"}) {
		t.Fatalf("got %v", asha.Related)
	}
	if got := w.entity("skill", "Kafka", sec).Related; !slices.Equal(got, []string{"Asha Rao"}) {
		t.Fatalf("got %v", got)
	}
	// A connection marked as wrong is not named.
	w.must(w.store.Correct(w.ctx, w.page(asha.ID, sec).Groups[1].Items[0].Sources[0].FactID, []string{sec.ID}, ActionHide))
	if got := w.entity("person", "Asha", sec).Related; slices.Contains(got, "Acme") {
		t.Fatalf("got %v", got)
	}
}

func TestReviews_CountedInBothSections(t *testing.T) {
	w := newWorld(t)
	a, b := w.section("u1", "Resumes", testSchema(), true), w.section("u1", "Partners", testSchema(), true)
	w.add(a, "Rahul Sharma", "r1@example.com")
	w.add(b, "Rahul Sharma", "r2@example.com")
	all := []string{a.ID, b.ID}
	list, err := w.store.ListSections(w.ctx, all, all)
	w.must(err)
	for _, sec := range list {
		one, err := w.store.Section(w.ctx, "u1", sec.ID)
		w.must(err)
		shown, err := w.store.Reviews(w.ctx, all, sec.ID)
		w.must(err)
		if sec.Reviews != 1 || one.Reviews != 1 || len(shown) != 1 {
			t.Fatalf("%s: %d in the list, %d on its page, %d shown", sec.Name, sec.Reviews, one.Reviews, len(shown))
		}
	}
}

func TestReviews_DifferentIsRemembered(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Rahul Sharma", "r1@example.com")
	doc := w.add(sec, "Rahul Sharma", "r2@example.com")
	w.must(w.store.Answer(w.ctx, w.reviews(sec)[0].ID, []string{sec.ID}, AnswerDifferent))
	w.save(sec, doc, about("Rahul Sharma", "r2@example.com"), nil)
	r := w.reviews(sec)
	if len(r) != 1 || r[0].Status != "apart" {
		t.Fatalf("asked again: %+v", r)
	}
	w.want("people", w.list("person", sec), "Rahul Sharma (1), Rahul Sharma (1)")

	// A wrong answer can be taken back and given again.
	w.must(w.store.Undo(w.ctx, r[0].ID, []string{sec.ID}))
	if r := w.reviews(sec); len(r) != 1 || r[0].Status != "open" {
		t.Fatalf("not open again: %+v", r)
	}
	w.must(w.store.Answer(w.ctx, r[0].ID, []string{sec.ID}, AnswerSame))
	w.want("joined", w.list("person", sec), "Rahul Sharma (2)")
}

// B joined A, then A joined C: each merge can still be undone on its own.
func TestReviews_UndoInAnyOrder(t *testing.T) {
	for _, firstMergeFirst := range []bool{true, false} {
		w := newWorld(t)
		sec := w.section("u1", "Resumes", testSchema(), true)
		for _, n := range []string{"1", "2", "3"} {
			w.add(sec, "Rahul Sharma", "r"+n+"@example.com", "Company "+n)
		}
		var done []string
		for range 2 {
			i := slices.IndexFunc(w.reviews(sec), func(r Review) bool { return r.Status == "open" })
			r := w.reviews(sec)[i]
			w.must(w.store.Answer(w.ctx, r.ID, []string{sec.ID}, AnswerSame))
			done = append(done, r.ID)
		}
		w.want("joined", w.list("person", sec), "Rahul Sharma (3)")
		if !firstMergeFirst {
			slices.Reverse(done)
		}
		for _, id := range done {
			w.must(w.store.Undo(w.ctx, id, []string{sec.ID}))
		}
		w.want("apart", w.list("person", sec), "Rahul Sharma (1), Rahul Sharma (1), Rahul Sharma (1)")
		var people []string
		w.must(w.store.db.Select(&people, `SELECT DISTINCT entity_id FROM graph_mentions WHERE type = 'person'`))
		for _, id := range people {
			if p := w.page(id, sec); len(p.Groups) != 1 || p.Groups[0].Total != 1 {
				t.Fatalf("each person keeps their own company: %+v", p.Groups)
			}
		}
	}
}

func TestSave_ModelDecisions(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "asha@example.com", "Contoso Technologies", "#Terraform")
	e := about("Ben Cole", "ben@example.com", "Contosso Technologies", "#Teraform", "#Java")

	doc := w.document(sec, "Ben Cole")
	pairs, err := w.store.similarPairs(w.ctx, sec, doc, e)
	w.must(err)
	if len(pairs) != 2 {
		t.Fatalf("pairs %+v", pairs)
	}
	for _, p := range pairs {
		if len(p.about) != 1 || len(p.known) != 1 {
			t.Fatalf("the model needs both sides' facts: %+v", p)
		}
	}
	client := &fakeClient{replies: []string{
		`{"answers":[{"pair":1,"same":"yes"}]}`,
		`{"answers":[{"pair":1,"same":"unsure"}]}`}}
	decisions, err := w.store.Decide(w.ctx, client, "m", sec, doc, e)
	w.must(err)
	w.save(sec, doc, e, decisions)

	w.want("companies", w.list("company", sec), "Contoso Technologies (2)")
	w.want("skills", w.list("skill", sec), "Java (1), Teraform (1), Terraform (1)")
	var open, merged *Review
	for _, r := range w.reviews(sec) {
		if r.Status == "open" {
			open = &r
		} else {
			merged = &r
		}
	}
	if open == nil || merged == nil || merged.DecidedBy != "model" || open.A.Name != "Terraform" {
		t.Fatalf("reviews: open %+v, merged %+v", open, merged)
	}
	// Nothing is left to ask when the file is read again.
	if pairs, err := w.store.similarPairs(w.ctx, sec, doc, e); err != nil || len(pairs) != 0 {
		t.Fatalf("pairs %+v, %v", pairs, err)
	}
	w.must(w.store.Undo(w.ctx, merged.ID, []string{sec.ID}))
	w.want("companies apart", w.list("company", sec), "Contoso Technologies (1), Contosso Technologies (1)")
}

func TestSave_AcronymIsAReasonToAsk(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "", "Contoso Media Group (CMG)")
	pairs, err := w.store.similarPairs(w.ctx, sec, "new", about("Ben Cole", "", "CMG"))
	w.must(err)
	if len(pairs) != 1 || pairs[0].name != "Contoso Media Group (CMG)" {
		t.Fatalf("pairs %+v", pairs)
	}
}

// The file says it itself, so no model is needed; but joining two known
// companies is the user's choice.
func TestSave_FormerNameOfAnotherCompany(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "", "Initech")
	w.add(sec, "Ben Cole", "", "Hooli")
	w.add(sec, "Cara Diaz", "", "Hooli (Previously Initech)")
	w.want("companies", w.list("company", sec), "Hooli (2), Initech (1)")
	if r := w.reviews(sec); len(r) != 1 || !strings.Contains(r[0].Reasons[0], "names both") {
		t.Fatalf("reviews %+v", r)
	}
}

func TestSeparateDocument(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "", "Acme")
	doc := w.add(sec, "Ben Cole", "", "ACME")
	acme := w.entity("company", "acme", sec)
	if _, err := w.store.SeparateDocument(w.ctx, acme.ID, doc, []string{"elsewhere"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	id, err := w.store.SeparateDocument(w.ctx, acme.ID, doc, []string{sec.ID})
	w.must(err)
	w.want("companies", w.list("company", sec), "ACME (1), Acme (1)")
	w.save(sec, doc, about("Ben Cole", "", "ACME"), nil)
	if p := w.page(id, sec); p.Files != 1 || p.Mentions[0].MatchedBy != matchedUser {
		t.Fatalf("page %+v", p)
	}
	if _, err := w.store.SeparateDocument(w.ctx, id, doc, []string{sec.ID}); !errors.Is(err, ErrDecided) {
		t.Fatalf("its only file: %v", err)
	}
	// Separating by mistake can be put right.
	r := w.reviews(sec)
	if len(r) != 1 || r[0].Status != "apart" {
		t.Fatalf("reviews %+v", r)
	}
	w.must(w.store.Undo(w.ctx, r[0].ID, []string{sec.ID}))
	w.must(w.store.Answer(w.ctx, r[0].ID, []string{sec.ID}, AnswerSame))
	w.want("one company again", w.list("company", sec), "ACME (2)")
}

func TestCorrections_SurviveReadingAgainAndUndo(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	doc := w.add(sec, "Asha Rao", "asha@example.com", "Acme", "#Kafka")
	asha := w.entity("person", "asha", sec)
	hidden := func(id string) (out []string) {
		for _, g := range w.page(id, sec).Groups {
			for _, c := range g.Items {
				if c.Hidden {
					out = append(out, c.Entity.Name)
				}
			}
		}
		return out
	}
	kafka := w.page(asha.ID, sec).Groups[0].Items[0].Sources[0].FactID
	if err := w.store.Correct(w.ctx, kafka, []string{"elsewhere"}, ActionHide); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	w.must(w.store.Correct(w.ctx, kafka, []string{sec.ID}, ActionHide))
	w.save(sec, doc, about("Asha Rao", "asha@example.com", "Acme", "#Kafka"), nil)
	if got := hidden(asha.ID); !slices.Equal(got, []string{"Kafka"}) {
		t.Fatalf("hidden: %v", got)
	}

	// Joined with another Asha Rao, the correction goes along, and back.
	w.add(sec, "Asha Rao", "other@example.com", "#Kafka")
	r := w.reviews(sec)[0]
	w.must(w.store.Answer(w.ctx, r.ID, []string{sec.ID}, AnswerSame))
	if got := hidden(r.A.EntityID); len(got) != 1 {
		t.Fatalf("after joining: %v", got)
	}
	w.must(w.store.Undo(w.ctx, r.ID, []string{sec.ID}))
	a, b := hidden(r.A.EntityID), hidden(r.B.EntityID)
	if len(a)+len(b) != 1 || len(hidden(asha.ID)) != 1 {
		t.Fatalf("after undo: %v %v", a, b)
	}

	fact := w.page(asha.ID, sec).Groups[0].Items[0].Sources[0].FactID
	w.must(w.store.Correct(w.ctx, fact, []string{sec.ID}, ActionClear))
	if got := hidden(asha.ID); len(got) != 0 {
		t.Fatalf("after clearing: %v", got)
	}
}

func TestRemoveDocument_KeepsWhatOthersMention(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	a := w.add(sec, "Rahul Sharma", "r1@example.com", "Acme", "#Kafka")
	b := w.add(sec, "Rahul Sharma", "r2@example.com", "Acme")
	r := w.reviews(sec)[0]
	w.must(w.store.Answer(w.ctx, r.ID, []string{sec.ID}, AnswerSame))

	w.must(w.store.RemoveDocument(w.ctx, a))
	w.want("companies", w.list("company", sec), "Acme (1)")
	w.want("skills", w.list("skill", sec), "")
	w.want("people", w.list("person", sec), "Rahul Sharma (1)")
	// The first address is forgotten with its file.
	w.add(sec, "Ravi Kumar", "r1@example.com")
	w.want("people after", w.list("person", sec), "Rahul Sharma (1), Ravi Kumar (1)")

	w.must(w.store.RemoveDocument(w.ctx, b))
	w.must(w.store.RemoveDocument(w.ctx, w.entityDocument(sec, "Ravi Kumar")))
	for _, table := range []string{"graph_entities", "graph_entity_keys", "graph_mentions", "graph_facts", "graph_match_reviews", "graph_corrections"} {
		if n := w.count(table); n != 0 {
			t.Errorf("%s has %d rows left", table, n)
		}
	}
	var waiting int
	w.must(w.store.db.Get(&waiting, `SELECT count(*) FROM graph_documents WHERE removed AND NOT in_graph`))
	if waiting != 3 {
		t.Errorf("%d files to take out of the graph database", waiting)
	}
}

func (w *world) entityDocument(sec Section, person string) string {
	return w.page(w.entity("person", person, sec).ID, sec).Mentions[0].DocumentID
}

func TestSave_DeletedDocumentIsNotStored(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	doc := w.document(sec, "gone")
	_, err := w.store.db.Exec(`UPDATE documents SET deleted_at = now() WHERE id = $1`, doc)
	w.must(err)
	if _, err := w.store.SaveDocument(w.ctx, sec, doc, about("Asha Rao", ""), nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestSave_AtTheSameMoment(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	var wg sync.WaitGroup
	for i := range 12 {
		doc := w.document(sec, fmt.Sprint("f", i))
		wg.Go(func() {
			if _, err := w.store.SaveDocument(w.ctx, sec, doc, about(fmt.Sprintf("Person %c", 'A'+i), "", "Acme", "#Kafka"), nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	w.want("companies", w.list("company", sec), "Acme (12)")
	w.want("skills", w.list("skill", sec), "Kafka (12)")
}

func TestSections_SharingIsFixedOnceThereAreFiles(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.must(w.store.UpdateSection(w.ctx, sec.ID, "New name", "", false))
	w.document(sec, "a")
	if err := w.store.UpdateSection(w.ctx, sec.ID, "x", "", true); !errors.Is(err, ErrSectionInUse) {
		t.Fatalf("got %v", err)
	}
	got, err := w.store.Section(w.ctx, "u1", sec.ID)
	w.must(err)
	if got.Name != "New name" || got.LinkAcross {
		t.Fatalf("got %+v", got)
	}
	if _, err := w.store.Section(w.ctx, "u2", sec.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user: %v", err)
	}
}

func TestSections_NewTypesMakeFilesOutdated(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "")
	w.must(w.store.UpdateSchema(w.ctx, sec.ID, testSchema())) // the same: nothing changes
	got, err := w.store.Section(w.ctx, "u1", sec.ID)
	w.must(err)
	if got.SchemaVersion != 1 || got.Outdated != 0 {
		t.Fatalf("got %+v", got)
	}
	changed := testSchema()
	changed.EntityTypes["city"] = EntityType{Label: "City", Kind: KindPlace, SameName: SameNameMerge}
	w.must(w.store.UpdateSchema(w.ctx, sec.ID, changed))
	got, err = w.store.Section(w.ctx, "u1", sec.ID)
	w.must(err)
	if got.SchemaVersion != 2 || got.Outdated != 1 {
		t.Fatalf("got %+v", got)
	}
}

// Different people behind one agency's address are never joined silently.
func TestSave_SameEmailWithAnotherSurnameIsAsked(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Rahul Sharma", "cv@agency.example", "Acme")
	w.add(sec, "Rahul Verma", "cv@agency.example", "Globex")
	w.want("people", w.list("person", sec), "Rahul Sharma (1), Rahul Verma (1)")
	if r := w.reviews(sec); len(r) != 1 || r[0].Reasons[0] != "Same email, different names" {
		t.Fatalf("reviews %+v", r)
	}
}

// A campus in brackets tells two apart; the model is asked, nothing is joined.
func TestSave_BracketsTellOrganizationsApart(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Asha Rao", "", "Institute of Technology (Delhi)")
	pairs, err := w.store.similarPairs(w.ctx, sec, "new", about("Ben Cole", "", "Institute of Technology (Bombay)"))
	w.must(err)
	if len(pairs) != 1 {
		t.Fatalf("pairs %+v", pairs)
	}
	w.add(sec, "Ben Cole", "", "Institute of Technology (Bombay)")
	w.want("companies", w.list("company", sec), "Institute of Technology (Bombay) (1), Institute of Technology (Delhi) (1)")
}

// One group, one web address, several companies.
func TestSave_SameDomainOfAGroupIsAsked(t *testing.T) {
	schema := testSchema()
	company := schema.EntityTypes["company"]
	company.Keys, company.Attrs = []string{"domain"}, []string{"domain"}
	schema.EntityTypes["company"] = company
	w := newWorld(t)
	sec := w.section("u1", "Companies", schema, true)
	for _, name := range []string{"Acme Motors", "Acme Steel", "Acme Motors India"} {
		w.save(sec, w.document(sec, name), Extraction{Subject: -1, Entities: []Entity{{Type: "company", Name: name, Attrs: map[string]string{"domain": "acme.example"}}}}, nil)
	}
	got := w.list("company", sec)
	if !strings.Contains(got, "Acme Steel (1)") || !strings.Contains(got, "(2)") {
		t.Fatalf("companies: %s", got)
	}
	if r := w.reviews(sec); len(r) != 1 || r[0].Reasons[0] != "Same domain, different names" {
		t.Fatalf("reviews %+v", r)
	}
}

// "Y. Wang" at one university is many people.
func TestSave_InitialsAreNotAFullName(t *testing.T) {
	schema := testSchema()
	author := schema.EntityTypes["person"]
	author.SameName = SameNameShared
	schema.EntityTypes["person"] = author
	w := newWorld(t)
	sec := w.section("u1", "Papers", schema, true)
	w.add(sec, "Y. Wang", "", "Nova Labs")
	w.add(sec, "Y. Wang", "", "Nova Labs")
	w.want("authors", w.list("person", sec), "Y. Wang (1), Y. Wang (1)")
	if r := w.reviews(sec); len(r) != 1 {
		t.Fatalf("reviews %+v", r)
	}
}

// The user's "Same" holds when the next reading words the name differently.
func TestSave_ReadingAgainWithALongerNameKeepsTheMatch(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	w.add(sec, "Rahul Sharma", "", "Acme")
	doc := w.add(sec, "Rahul Sharma", "", "Globex")
	w.must(w.store.Answer(w.ctx, w.reviews(sec)[0].ID, []string{sec.ID}, AnswerSame))
	w.save(sec, doc, about("Rahul K. Sharma", "", "Globex"), nil)
	if rows, _, err := w.store.ListEntities(w.ctx, []string{sec.ID}, EntityFilter{Type: "person", Limit: 10}); err != nil || len(rows) != 1 || rows[0].Files != 2 {
		t.Fatalf("people %+v, %v", rows, err)
	}
	if r := w.reviews(sec); len(r) != 1 || r[0].Status != "merged" {
		t.Fatalf("reviews %+v", r)
	}
}

// A mark made while two things are joined holds for both once they are apart.
func TestCorrections_StayWhenThingsAreTakenApart(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	hidden := func(id string) bool {
		t.Helper()
		items := w.page(id, sec).Groups[0].Items
		return len(items) == 1 && items[0].Hidden
	}
	hide := func(id string) {
		t.Helper()
		w.must(w.store.Correct(w.ctx, w.page(id, sec).Groups[0].Items[0].Sources[0].FactID, []string{sec.ID}, ActionHide))
	}
	w.add(sec, "Asha Rao", "a1@example.com", "#Kafka")
	w.add(sec, "Asha Rao", "a2@example.com", "#Kafka")
	r := w.reviews(sec)[0]
	w.must(w.store.Answer(w.ctx, r.ID, []string{sec.ID}, AnswerSame))
	hide(r.A.EntityID)
	w.must(w.store.Undo(w.ctx, r.ID, []string{sec.ID}))
	if !hidden(r.A.EntityID) || !hidden(r.B.EntityID) {
		t.Fatal("after undo the connection is back")
	}

	w.add(sec, "Ben Cole", "b@example.com", "#Rust")
	doc := w.add(sec, "Ben Cole", "b@example.com", "#Rust")
	ben := w.entity("person", "ben", sec).ID
	hide(ben)
	id, err := w.store.SeparateDocument(w.ctx, ben, doc, []string{sec.ID})
	w.must(err)
	if !hidden(ben) || !hidden(id) {
		t.Fatal("after separating the connection is back")
	}
}

// A decision can be undone however many questions are open.
func TestReviews_ManyOpenOnesDoNotHideDecisions(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	for i := range maxReviews + 2 {
		name := fmt.Sprintf("Asha Rao%c%c", 'a'+i/26, 'a'+i%26)
		w.add(sec, name, "")
		w.add(sec, name, "")
	}
	first := w.reviews(sec)[0]
	w.must(w.store.Answer(w.ctx, first.ID, []string{sec.ID}, AnswerSame))
	if !slices.ContainsFunc(w.reviews(sec), func(r Review) bool { return r.ID == first.ID }) {
		t.Fatal("the decision is not listed")
	}
}
