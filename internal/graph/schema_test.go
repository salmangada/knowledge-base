package graph

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestTemplates_ShippedOnesAreValid(t *testing.T) {
	var ids []string
	for _, tpl := range Templates() {
		ids = append(ids, tpl.ID)
		if tpl.Schema.Name == "" || tpl.Schema.Description == "" {
			t.Errorf("%s needs a name and a description", tpl.ID)
		}
	}
	if got := strings.Join(ids, " "); got != "resume research company" {
		t.Fatalf("templates: %s", got)
	}
}

func TestLoadTemplates_RejectsUnknownFields(t *testing.T) {
	_, err := loadTemplates(fstest.MapFS{"x.yaml": {Data: []byte("name: X\nentity_typs: {}\n")}})
	if err == nil {
		t.Fatal("a misspelled field must be an error")
	}
}

func testSchema() Schema {
	return Schema{
		Name: "Test", DocumentSubject: "person",
		EntityTypes: map[string]EntityType{
			"person":  {Label: "Person", Kind: KindPerson, Keys: []string{"email", "phone"}, SameName: SameNameAsk, Attrs: []string{"email", "phone"}},
			"company": {Label: "Company", Kind: KindOrganization, SameName: SameNameMerge},
			"skill":   {Label: "Skill", Kind: KindTopic, SameName: SameNameMerge},
		},
		RelationTypes: map[string]RelationType{
			"WORKED_AT": {Label: "worked at", From: []string{"person"}, To: []string{"company"}, Attrs: []string{"title"}, Dates: true},
			"HAS_SKILL": {Label: "knows", From: []string{"person"}, To: []string{"skill"}},
		},
	}
}

func TestSchemaValidate(t *testing.T) {
	if err := testSchema().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Schema){
		"no types":            func(s *Schema) { s.EntityTypes = nil },
		"unknown kind":        func(s *Schema) { s.EntityTypes["skill"] = EntityType{Label: "S", Kind: "thing", SameName: "ask"} },
		"type name":           func(s *Schema) { s.EntityTypes["Bad Name"] = s.EntityTypes["skill"] },
		"no label":            func(s *Schema) { s.EntityTypes["skill"] = EntityType{Kind: KindTopic, SameName: "ask"} },
		"people by name":      func(s *Schema) { s.EntityTypes["person"] = EntityType{Label: "P", Kind: KindPerson, SameName: "merge"} },
		"people as someone's": func(s *Schema) { s.EntityTypes["person"] = EntityType{Label: "P", Kind: KindPerson, SameName: "own"} },
		"same_name missing":   func(s *Schema) { s.EntityTypes["skill"] = EntityType{Label: "S", Kind: KindTopic} },
		"unknown key": func(s *Schema) {
			s.EntityTypes["skill"] = EntityType{Label: "S", Kind: KindTopic, SameName: "ask", Keys: []string{"color"}}
		},
		"relation name": func(s *Schema) { s.RelationTypes["KNOWS]->() DELETE"] = s.RelationTypes["HAS_SKILL"] },
		"relation to no type": func(s *Schema) {
			s.RelationTypes["X"] = RelationType{Label: "x", From: []string{"person"}, To: []string{"car"}}
		},
		"relation without sides": func(s *Schema) { s.RelationTypes["X"] = RelationType{Label: "x"} },
		"empty other name": func(s *Schema) {
			s.EntityTypes["skill"] = EntityType{Label: "S", Kind: KindTopic, SameName: "ask", Aliases: map[string][]string{"Go": {" "}}}
		},
		"unknown subject": func(s *Schema) { s.DocumentSubject = "car" },
		"too many types": func(s *Schema) {
			for i := range maxTypes + 1 {
				s.EntityTypes["t"+strings.Repeat("x", i)] = s.EntityTypes["skill"]
			}
		},
	} {
		s := testSchema()
		change(&s)
		if err := s.Validate(); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}
