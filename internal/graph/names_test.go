package graph

import (
	"slices"
	"testing"
)

func sameName(kind Kind, a, b string) bool {
	fa, fb := NameForms(kind, a), NameForms(kind, b)
	return slices.ContainsFunc(fa.Names, func(n string) bool { return slices.Contains(fb.Names, n) })
}

func TestNameForms_SameThing(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		a, b string
	}{
		{KindOrganization, "Acme Pvt. Ltd.", "ACME"},
		{KindOrganization, "Acme", "Acme, Inc."},
		{KindOrganization, "The Boring Company", "Boring Company"},
		{KindOrganization, "Northwind Cloud Private Limited", "Northwind Cloud"},
		{KindOrganization, "Northwind Cloud (Previously Blue Harbor)", "Blue Harbor Pvt. Ltd."},
		{KindOrganization, "Northwind Cloud (formerly BLUE HARBOR)", "Northwind Cloud Private Limited"},
		{KindOrganization, "AT&T", "AT & T"},
		{KindOrganization, "Nestlé S.A.", "Nestle"},
		{KindOrganization, "L'Oréal", "L’Oréal"},
		{KindTopic, "Node.js", "NodeJS"},
		{KindTopic, "Node.js", "node js"},
		{KindTopic, "CI/CD", "CI CD"},
		{KindTopic, "Spring boot", "SpringBoot"},
		{KindTopic, ".NET", "dotnet"},
		{KindTopic, "e-commerce", "Ecommerce"},
		{KindPerson, "ASHA  RAO", "Asha Rao"},
		{KindPerson, "Dr. Asha Rao", "Asha Rao, PhD"},
		{KindWork, "Attention Is All You Need.", "attention is all you need"},
		{KindProduct, "Disney+", "Disney Plus"},
		{KindOrganization, "University of Somewhere (North)", "University of Somewhere North"},
	} {
		if !sameName(tc.kind, tc.a, tc.b) {
			t.Errorf("%s: %q and %q must be the same: %v, %v", tc.kind, tc.a, tc.b, NameForms(tc.kind, tc.a), NameForms(tc.kind, tc.b))
		}
	}
}

func TestNameForms_DifferentThings(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		a, b string
	}{
		{KindTopic, "C", "C++"},
		{KindTopic, "C", "C#"},
		{KindTopic, "C++", "C#"},
		{KindTopic, ".NET", "Net"},
		{KindTopic, "Java", "JavaScript"},
		{KindTopic, "Spring", "Spring Boot"},
		{KindTopic, "R", "Rust"},
		{KindOrganization, "Bank of India", "Bank of USA"},
		{KindOrganization, "State Bank of India", "State Bank of US"},
		{KindOrganization, "Air India Limited", "Air"},
		{KindOrganization, "Coal India Limited", "Coal Limited"},
		{KindOrganization, "Life Insurance Corporation of India", "Life Insurance"},
		{KindOrganization, "Acme Labs", "Acme"},
		{KindOrganization, "Contoso Media Group(CMG)", "Central Motor Group (CMG)"},
		{KindOrganization, "Infosys India", "Infosys"}, // alike: the model or the user decides
		{KindPerson, "Asha Rao", "Asha Roy"},
		{KindOrganization, "Institute of Technology (Delhi)", "Institute of Technology (Bombay)"},
		{KindOrganization, "Institute of Technology (Delhi)", "Institute of Technology"},
		{KindProduct, "Disney", "Disney+"},
		{KindProduct, "Notepad", "Notepad++"},
	} {
		if sameName(tc.kind, tc.a, tc.b) {
			t.Errorf("%s: %q and %q must stay apart: %v, %v", tc.kind, tc.a, tc.b, NameForms(tc.kind, tc.a), NameForms(tc.kind, tc.b))
		}
	}
}

func TestNameForms_KeepsSomethingToMatch(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		name string
	}{
		{KindOrganization, "Limited"}, {KindOrganization, "The Company"}, {KindOrganization, "株式会社"},
		{KindTopic, "C"}, {KindTopic, "++"}, {KindPerson, "Dr."}, {KindPerson, "李雷"},
	} {
		if f := NameForms(tc.kind, tc.name); len(f.Names) == 0 || f.Names[0] == "" {
			t.Errorf("%s %q has no name to match on", tc.kind, tc.name)
		}
	}
	if f := NameForms(KindOrganization, " -- "); len(f.Names) != 0 {
		t.Errorf("punctuation is not a name: %v", f.Names)
	}
}

func TestNameForms_Acronym(t *testing.T) {
	f := NameForms(KindOrganization, "Contoso Media Group(CMG)")
	if !slices.Equal(f.Names, []string{"contoso media group"}) || !slices.Equal(f.Acronyms, []string{"cmg"}) {
		t.Fatalf("got %+v", f)
	}
	// Other text in brackets may tell two apart: the name without it is a hint.
	f = NameForms(KindOrganization, "Northwind Cloud India Private Limited(Invoicing software for hotels)")
	if slices.Contains(f.Names, "northwind cloud india") || f.Bare != "northwind cloud india" || len(f.Acronyms) != 0 {
		t.Fatalf("got %+v", f)
	}
}

func TestKeyValue(t *testing.T) {
	for _, tc := range []struct{ typ, in, want string }{
		{"email", " Asha.Rao@Example.COM ", "asha.rao@example.com"},
		{"email", "not an email", ""},
		{"phone", "+91 98765 43210", "9876543210"},
		{"phone", "098765-43210", "9876543210"},
		{"phone", "(987) 654 3210", "9876543210"},
		{"phone", "12345", ""},
		{"phone", "2345 6789", "23456789"},
		{"phone", "+65 2011 2015", "6520112015"},
		{"phone", "020 1946 0123", "2019460123"},
		{"phone", "2011 - 2015", ""},
		{"phone", "2011-2015", ""},
		{"phone", "411001 2016 - 2019", ""},
		{"phone", "01.2019 - 12.2020", ""},
		{"phone", "2020-01-15", ""},
		{"domain", "https://www.Acme.com/about?x=1", "acme.com"},
		{"domain", "acme", ""},
		{"domain", "sharma.traders@gmail.com", ""},
		{"domain", "gmail.com", ""},
		{"domain", "linkedin.com/company/acme", ""},
		{"doi", "https://doi.org/10.1000/XYZ.123", "10.1000/xyz.123"},
		{"doi", "doi:10.1000/xyz.123.", "10.1000/xyz.123"},
		{"doi", "xyz", ""},
		{"color", "red", ""},
	} {
		if got := KeyValue(tc.typ, tc.in); got != tc.want {
			t.Errorf("%s %q: got %q, want %q", tc.typ, tc.in, got, tc.want)
		}
	}
}

func TestCompatiblePersonNames(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"Asha Rao", "ASHA RAO", true},
		{"Asha Rao", "A. Rao", true},
		{"Asha K. Rao", "Asha Rao", true},
		{"Asha Rao", "Asha", true},
		{"Asha Rao", "Asha Mehta", false},
		{"Asha Rao", "Asha R.", true},
		{"Asha Rao", "Asha R. Rao", true},
		{"Asha Rao", "Ben Cole", false},
		{"Asha Rao", "Ben Rao", false}, // family sharing a phone
		{"Asha Rao", "B. Rao", false},
	} {
		if got := compatiblePersonNames(tc.a, tc.b); got != tc.want {
			t.Errorf("%q / %q: got %v", tc.a, tc.b, got)
		}
	}
}

// A usual name is added to the written one, so a section without the list
// still finds "RAG" as written.
func TestAliases(t *testing.T) {
	resume, _ := TemplateByID("resume")
	skill := resume.Schema.EntityTypes["skill"]
	for _, pair := range [][2]string{{"K8s", "Kubernetes"}, {"AWS", "Amazon Web Services"}, {"Amazon AWS", "AWS"}, {"Golang", "Go"}, {"Postgres", "PostgreSQL"}, {"REST APIs", "RESTful"}} {
		a, b := skill.nameForms(pair[0]), skill.nameForms(pair[1])
		if !slices.ContainsFunc(a.Names, func(n string) bool { return slices.Contains(b.Names, n) }) {
			t.Errorf("%q and %q must be the same: %v, %v", pair[0], pair[1], a, b)
		}
	}
	if got := skill.nameForms("RAG").Names; !slices.Equal(got, []string{"rag", "retrievalaugmentedgeneration"}) {
		t.Errorf("got %v", got)
	}
	if got := skill.nameForms("Spark Streaming").Names; len(got) != 1 {
		t.Errorf("got %v", got)
	}
}
