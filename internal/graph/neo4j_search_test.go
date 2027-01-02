package graph

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// graphOf writes connections such as "s1: Asha WORKED_AT Acme 2020-01-01
// 2023-06-30" ("now" for one that goes on). A name is its own id; what it is
// follows from the connection.
func graphOf(t *testing.T, lines ...string) *Neo4jIndex {
	t.Helper()
	n := graphDatabase(t)
	kinds := map[string][2]Kind{
		"WORKED_AT": {KindPerson, KindOrganization}, "HAS_SKILL": {KindPerson, KindTopic}, "WROTE": {KindPerson, KindWork},
		"ABOUT": {KindWork, KindTopic}, "PARTNER_OF": {KindOrganization, KindOrganization},
	}
	for i, l := range lines {
		section, rest, _ := strings.Cut(l, ": ")
		p := append(strings.Fields(rest), "", "")
		f := IndexFact{ID: p[0] + "-" + p[2], Subject: p[0], Object: p[2], Type: p[1], From: p[3], To: p[4], Confidence: 0.9}
		if f.To == "now" {
			f.To, f.Ongoing = "", true
		}
		k := kinds[p[1]]
		if err := n.ReplaceDocument(context.Background(), IndexDocument{ID: fmt.Sprint("d", i), SectionID: section, Facts: []IndexFact{f},
			Entities: []IndexEntity{{ID: p[0], Name: p[0], Kind: string(k[0])}, {ID: p[2], Name: p[2], Kind: string(k[1])}}}); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

// found words matches as "Asha(0:Java 1:Kafka) Ben(0:Java)".
func found(t *testing.T, list []Match, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range list {
		var hits []string
		for _, h := range m.Hits {
			if h.Shared != "" {
				hits = append(hits, h.Shared)
			} else {
				hits = append(hits, fmt.Sprint(h.Condition, ":", strings.Join(h.Facts, "+")))
			}
		}
		slices.Sort(hits)
		out = append(out, m.ID+"("+strings.Join(hits, " ")+")")
	}
	return strings.Join(out, " ")
}

func expect(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n got %s\nwant %s", what, got, want)
	}
}

func TestNeo4jSearch_FindRanksByConditionsMet(t *testing.T) {
	n := graphOf(t,
		"s1: Ben HAS_SKILL Java", "s1: Asha HAS_SKILL Java", "s1: Asha HAS_SKILL Kafka", "s1: Asha WORKED_AT Acme 2020-01-01 2023-06-30",
		"s1: Ben WORKED_AT Acme 2022-01-01 now", "s2: Ben HAS_SKILL Kafka", "s1: Acme PARTNER_OF Globex")
	ctx := context.Background()
	java, kafka := FindCondition{Connection: "HAS_SKILL", Entities: []string{"Java"}}, FindCondition{Connection: "HAS_SKILL", Entities: []string{"Kafka"}}

	got, err := n.Find(ctx, KindPerson, []FindCondition{java, kafka}, []string{"s1"})
	expect(t, "two skills", found(t, got, err), "Asha(0:Asha-Java 1:Asha-Kafka) Ben(0:Ben-Java)")
	got, err = n.Find(ctx, KindPerson, []FindCondition{java, kafka}, []string{"s1", "s2"})
	expect(t, "with the other section", found(t, got, err), "Asha(0:Asha-Java 1:Asha-Kafka) Ben(0:Ben-Java 1:Ben-Kafka)")
	got, err = n.Find(ctx, KindPerson, []FindCondition{{Connection: "WORKED_AT", Ongoing: true, Entities: []string{"Acme"}}}, []string{"s1"})
	expect(t, "who works there now", found(t, got, err), "Ben(0:Ben-Acme)")
	got, err = n.Find(ctx, KindPerson, []FindCondition{{Entities: []string{"Acme"}}}, []string{"s1"})
	expect(t, "any connection", found(t, got, err), "Asha(0:Asha-Acme) Ben(0:Ben-Acme)")
	got, err = n.Find(ctx, KindOrganization, []FindCondition{{Connection: "WORKED_AT", Inverse: true, Entities: []string{"Asha"}}}, []string{"s1"})
	expect(t, "where Asha worked", found(t, got, err), "Acme(0:Asha-Acme)")
	got, err = n.Find(ctx, KindOrganization, []FindCondition{{Connection: "PARTNER_OF", Inverse: true, Entities: []string{"Globex"}}}, []string{"s1"})
	expect(t, "the wrong direction", found(t, got, err), "")
	got, err = n.Find(ctx, KindPerson, []FindCondition{java}, []string{})
	expect(t, "no section", found(t, got, err), "")
}

func TestNeo4jSearch_TogetherAtTheSameTime(t *testing.T) {
	n := graphOf(t,
		"s1: Asha WORKED_AT Acme 2020-01-01 2023-06-30", "s1: Ben WORKED_AT Acme 2023-01-01 now", "s1: Cara WORKED_AT Acme 2023-07-01 2024-01-01",
		"s1: Dev WORKED_AT Acme", "s2: Eve WORKED_AT Acme 2021-01-01 2022-01-01", "s1: Finn HAS_SKILL Acme", "s1: Gia WORKED_AT Acme 2022-05-01")
	ctx := context.Background()
	got, err := n.Together(ctx, "Asha", "WORKED_AT", true, []string{"s1"})
	expect(t, "same time", found(t, got, err), "Ben(Acme) Gia(Acme)")
	got, err = n.Together(ctx, "Asha", "WORKED_AT", false, []string{"s1"})
	expect(t, "any time", found(t, got, err), "Ben(Acme) Cara(Acme) Dev(Acme) Gia(Acme)")
	got, err = n.Together(ctx, "Cara", "WORKED_AT", true, []string{"s1", "s2"})
	expect(t, "one that goes on", found(t, got, err), "Ben(Acme)")
}

func TestNeo4jSearch_AnEndInAnotherFileCounts(t *testing.T) {
	n := graphDatabase(t)
	ctx := context.Background()
	// Each line is a file: who, and the periods at Acme it gives.
	for i, f := range [][]string{
		{"Asha", "2020-01-01 now"}, {"Asha", "2020-01-01 2022-06-30"}, // left since
		{"Ben", "2023-01-01 now"},
		{"Cara", "2021-01-01 now"}, {"Cara", "2021-01-01 2022-12-31", "2023-01-01 now"}, // a new job there
		{"Dev", "2015-01-01 2016-01-01"}, {"Dev", "2022-01-01 now"}, // came back
	} {
		d := IndexDocument{ID: fmt.Sprint("d", i), SectionID: "s1", Entities: []IndexEntity{{ID: f[0], Name: f[0], Kind: "person"}, {ID: "Acme", Name: "Acme", Kind: "organization"}}}
		for j, p := range f[1:] {
			from, to, _ := strings.Cut(p, " ")
			fact := IndexFact{ID: fmt.Sprint(f[0], i, j), Subject: f[0], Object: "Acme", Type: "WORKED_AT", From: from, To: to, Confidence: 0.9}
			if to == "now" {
				fact.To, fact.Ongoing = "", true
			}
			d.Facts = append(d.Facts, fact)
		}
		if err := n.ReplaceDocument(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	names := func(list []Match, err error) string {
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range list {
			out = append(out, strings.TrimPrefix(m.With+"+"+m.ID, "+"))
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	expect(t, "pairs", names(n.Together(ctx, "", "WORKED_AT", true, []string{"s1"})), "Asha+Cara Asha+Dev Ben+Cara Ben+Dev Cara+Dev")
	expect(t, "who works there now", names(n.Find(ctx, KindPerson, []FindCondition{{Connection: "WORKED_AT", Ongoing: true, Entities: []string{"Acme"}}}, []string{"s1"})), "Ben Cara Dev")
}

func TestNeo4jSearch_SimilarCountsRareThingsMore(t *testing.T) {
	n := graphOf(t,
		"s1: Asha WROTE P1", "s1: P1 ABOUT ML", "s1: P1 ABOUT Routing", "s1: Ben WROTE P2", "s1: P2 ABOUT Routing",
		"s1: Cara WROTE P3", "s1: P3 ABOUT ML", "s1: Dev WROTE P4", "s1: P4 ABOUT ML", "s1: Eve WROTE P5", "s1: P5 ABOUT ML",
		"s2: Finn WROTE P6", "s2: P6 ABOUT Routing", "s1: Gia HAS_SKILL Go", "s1: Hal HAS_SKILL Go")
	ctx := context.Background()
	got, err := n.Similar(ctx, "Asha", []string{"s1"})
	expect(t, "authors", found(t, got, err), "Ben(Routing) Cara(ML) Dev(ML) Eve(ML)")
	got, err = n.Similar(ctx, "Gia", []string{"s1"})
	expect(t, "shared directly", found(t, got, err), "Hal(Go)")
}

func TestNeo4jSearch_Paths(t *testing.T) {
	n := graphOf(t,
		"s1: Ben WORKED_AT Acme", "s1: Acme PARTNER_OF Nova", "s1: Lin WORKED_AT Nova", "s2: Ben WORKED_AT Nova", "s1: Zoe HAS_SKILL Go")
	ctx := context.Background()
	got, err := n.Paths(ctx, "Ben", "Lin", []string{"s1"})
	expect(t, "path", fmt.Sprint(got, err), "[[Ben-Acme Acme-Nova Lin-Nova]] <nil>")
	got, err = n.Paths(ctx, "Ben", "Lin", []string{"s1", "s2"})
	expect(t, "shortest first", fmt.Sprint(got[0], err), "[Ben-Nova Lin-Nova] <nil>")
	got, err = n.Paths(ctx, "Ben", "Zoe", []string{"s1"})
	expect(t, "none", fmt.Sprint(got, err), "[] <nil>")
}
