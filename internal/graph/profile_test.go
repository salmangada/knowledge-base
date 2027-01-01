package graph

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"
)

// resumes is a section made from the shipped template.
func (w *world) resumes(change func(*Schema)) Section {
	w.t.Helper()
	tpl, _ := TemplateByID("resume")
	sec := Section{ID: uuid.NewString(), UserID: "u1", Name: "Resumes", Template: tpl.ID, Schema: tpl.Schema, LinkAcross: true}
	if change != nil {
		change(&sec.Schema)
	}
	w.must(w.store.CreateSection(w.ctx, sec))
	return sec
}

func versions(p EntityPage) string {
	var out []string
	for _, v := range p.Versions {
		out = append(out, fmt.Sprintf("v%d %s %s", v.No, v.FileName, v.Details["email"]))
	}
	return strings.Join(out, ", ")
}

func TestEntity_EachResumeIsAVersion(t *testing.T) {
	w := newWorld(t)
	sec := w.resumes(nil)
	add := func(file string, links ...string) {
		doc := w.document(sec, file)
		w.save(sec, doc, about("Asha Rao", "a@example.com", links...), nil)
	}
	add("new.pdf", "Acme: 2020-01 to 2023-06", "Globex: 2023-07 to present")
	add("old.pdf", "Acme: 2020-01 to present") // the older one, though added last
	page := w.page(w.entity("person", "Asha", sec).ID, sec)
	w.want("versions", versions(page), "v2 new.pdf a@example.com, v1 old.pdf a@example.com")
	if page.Profile == nil || page.Profile.Headline != "headline" || slices.ContainsFunc(page.Profile.Parts, func(p ProfilePart) bool { return p.Off }) {
		t.Fatalf("profile: %+v", page.Profile)
	}
	// Two jobs that go on: the last started comes first.
	if first := page.Groups[0].Items[0].Entity.Name; first != "Globex" {
		t.Fatalf("first job: %s", first)
	}

	if p := w.page(w.entity("company", "Acme", sec).ID, sec); p.Profile != nil || p.Versions != nil {
		t.Fatalf("a company has the profile of a candidate: %+v", p.Profile)
	}
	// A section without the template shows people as before.
	own := w.section("u2", "Own", testSchema(), true)
	w.add(own, "Ben Cole", "b@example.com")
	if p := w.page(w.entity("person", "Ben", own).ID, own); p.Profile != nil {
		t.Fatalf("profile without a template: %+v", p.Profile)
	}
}

func TestEntity_ProfileSaysWhatIsNotReadYet(t *testing.T) {
	w := newWorld(t)
	sec := w.resumes(func(s *Schema) { // made before projects were added
		s.RelationTypes = map[string]RelationType{"WORKED_AT": s.RelationTypes["WORKED_AT"]}
	})
	w.add(sec, "Asha Rao", "a@example.com", "Acme: 2020 to present")
	for _, part := range w.page(w.entity("person", "Asha", sec).ID, sec).Profile.Parts {
		if part.Off != (part.Connection != "WORKED_AT") {
			t.Errorf("%s off: %v", part.Title, part.Off)
		}
	}
	tpl, _ := TemplateByID("resume")
	if slices.ContainsFunc(tpl.Profile.Parts, func(p ProfilePart) bool { return p.Off }) {
		t.Fatal("the template itself was changed")
	}
}

func TestSaveDocument_ProjectsBelongToTheirPeople(t *testing.T) {
	w := newWorld(t)
	sec := w.resumes(nil)
	w.add(sec, "Asha Rao", "a@example.com", "+Portfolio website")
	w.add(sec, "Ben Cole", "b@example.com", "+Portfolio Website")
	w.add(sec, "Asha Rao", "a@example.com", "+portfolio website")
	w.want("projects", w.list("project", sec), "Portfolio Website (1), Portfolio website (2)")
	if r := w.reviews(sec); len(r) != 0 {
		t.Fatalf("asked about projects: %+v", r)
	}
}

func TestLoadTemplates_ChecksTheProfile(t *testing.T) {
	const schema = `
name: S
document_subject: person
entity_types:
  person: {label: P, kind: person, same_name: ask, attrs: [headline]}
  skill: {label: S, kind: topic, same_name: merge}
relation_types:
  KNOWS: {label: knows, from: [person], to: [skill], attrs: [level]}
  USED_BY: {label: used by, from: [skill], to: [person]}
profile:
`
	for name, tc := range map[string]struct {
		profile string
		ok      bool
	}{
		"fine":                   {"  headline: headline\n  parts: [{connection: KNOWS, title: Skills, show: chips, main: level}]", true},
		"unknown headline":       {"  headline: motto\n  parts: []", false},
		"unknown connection":     {"  parts: [{connection: LIKES, title: Likes, show: chips}]", false},
		"starts at another type": {"  parts: [{connection: USED_BY, title: Used, show: chips}]", false},
		"no title":               {"  parts: [{connection: KNOWS, show: chips}]", false},
		"unknown look":           {"  parts: [{connection: KNOWS, title: Skills, show: pie}]", false},
		"unknown main detail":    {"  parts: [{connection: KNOWS, title: Skills, show: chips, main: years}]", false},
	} {
		_, err := loadTemplates(fstest.MapFS{"s.yaml": {Data: []byte(schema + tc.profile)}})
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
