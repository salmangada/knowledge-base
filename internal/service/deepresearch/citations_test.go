package deepresearch

import (
	"reflect"
	"strings"
	"testing"
)

func all(int) bool { return true }

func TestRenumber_Basic(t *testing.T) {
	out, order := Renumber("A [7]. B [3][7]. C [3, 9].", all)
	if out != "A [1]. B [2][1]. C [2, 3]." {
		t.Fatalf("got %q", out)
	}
	if !reflect.DeepEqual(order, []int{7, 3, 9}) {
		t.Fatalf("order %v", order)
	}
}

func TestRenumber_RangeExpanded(t *testing.T) {
	out, order := Renumber("X [4-6]", all)
	if out != "X [1, 2, 3]" || !reflect.DeepEqual(order, []int{4, 5, 6}) {
		t.Fatalf("got %q %v", out, order)
	}
	out, order = Renumber("X [4-40]", all)
	if out != "X [1, 2]" || !reflect.DeepEqual(order, []int{4, 40}) {
		t.Fatalf("got %q %v", out, order)
	}
	out, order = Renumber("X [6–4] [4–5]", all) // reversed, then en dash
	if out != "X [1, 2] [2, 3]" || !reflect.DeepEqual(order, []int{6, 4, 5}) {
		t.Fatalf("got %q %v", out, order)
	}
}

func TestRenumber_NormalisesSLabelsAndDropsUnknown(t *testing.T) {
	out, order := Renumber("A [S12]. B [12, 99]. C [99].", func(id int) bool { return id == 12 })
	if out != "A [1]. B [1]. C." {
		t.Fatalf("got %q", out)
	}
	if !reflect.DeepEqual(order, []int{12}) {
		t.Fatalf("order %v", order)
	}
	out, _ = Renumber("[S3, S4]", all)
	if out != "[1, 2]" {
		t.Fatalf("got %q", out)
	}
}

func TestRenumber_IgnoresLinksAndFootnoteDefs(t *testing.T) {
	in := "[1](http://x) and code `[3]`\n[2]: def\n  [4]: indented def"
	out, order := Renumber(in, all)
	if out != in || len(order) != 0 {
		t.Fatalf("got %q %v", out, order)
	}
}

func TestRenumber_MidSentenceColonIsACitation(t *testing.T) {
	out, order := Renumber("Shown in [7]: the data agrees.\n[7]: def", all)
	if out != "Shown in [1]: the data agrees.\n[7]: def" || !reflect.DeepEqual(order, []int{7}) {
		t.Fatalf("got %q %v", out, order)
	}
	got := FilterCitations("Shown in [7]: yes", func(int) bool { return false })
	if got != "Shown in: yes" {
		t.Fatalf("filter got %q", got)
	}
}

func TestRewrite_DroppedGroupTakesDanglingSpace(t *testing.T) {
	none := func(int) bool { return false }
	cases := map[string]string{
		"ranking [9].":          "ranking.",
		"ranking [9] [8], then": "ranking, then",
		"end [9]\nnext":         "end\nnext",
		"end [9]":               "end",
		"a [9]) b":              "a) b",
		"keep [9] word":         "keep  word",
		"`code ` [9].":          "`code `.",
		"why [9]? because [9]!": "why? because!",
	}
	for in, want := range cases {
		if got, _ := Renumber(in, none); got != want {
			t.Errorf("Renumber(%q)=%q want %q", in, got, want)
		}
		if got := FilterCitations(in, none); got != want {
			t.Errorf("FilterCitations(%q)=%q want %q", in, got, want)
		}
	}
	if got := FilterCitations("x [1] [9].", func(id int) bool { return id == 1 }); got != "x [1]." {
		t.Errorf("got %q", got)
	}
}

func TestRenumber_SkipsFencedCode(t *testing.T) {
	in := "a [5]\n```go\nx := y[7]\n[8]\n```\nb [8]\n``double `[9]` tick``\n"
	out, order := Renumber(in, all)
	want := "a [1]\n```go\nx := y[7]\n[8]\n```\nb [2]\n``double `[9]` tick``\n"
	if out != want || !reflect.DeepEqual(order, []int{5, 8}) {
		t.Fatalf("got %q %v", out, order)
	}
}

func TestRenumber_ThreeDigit(t *testing.T) {
	out, _ := Renumber("[123]", all)
	if out != "[1]" {
		t.Fatalf("got %q", out)
	}
	out, order := Renumber("[1234]", all)
	if out != "[1234]" || len(order) != 0 {
		t.Fatalf("got %q", out)
	}
}

func TestRenumber_DedupeInGroup(t *testing.T) {
	out, _ := Renumber("[5, 5, 6, 5]", all)
	if out != "[1, 2]" {
		t.Fatalf("got %q", out)
	}
}

func TestReferenceList(t *testing.T) {
	got := ReferenceList([]*Source{
		{Kind: SourceWeb, Title: "T", URL: "https://www.nature.com/x"},
		{Kind: SourceKB, Title: "Q3 notes", KBName: "Finance"},
	})
	if !strings.HasPrefix(got, "## References\n\n") {
		t.Fatalf("prefix: %q", got)
	}
	for _, l := range []string{"1. [T](https://www.nature.com/x) — nature.com", "2. Q3 notes — Finance"} {
		if !strings.Contains(got, l) {
			t.Fatalf("missing %q in %q", l, got)
		}
	}
}

func TestReferenceList_EscapesTitlesAndURLs(t *testing.T) {
	got := ReferenceList([]*Source{
		{Kind: SourceWeb, Title: "Notes [5] *draft*", URL: "https://x.io/a b(c)"},
		{Kind: SourceWeb, Title: "Evil", URL: "javascript:alert(1)"},
		{Kind: SourceKB, Title: "KB [2]", KBName: "Team_[x]"},
	})
	for _, l := range []string{
		`1. [Notes \[5\] \*draft\*](https://x.io/a%20b%28c%29) — x.io`,
		"2. Evil\n",
		`3. KB \[2\] — Team\_\[x\]`,
	} {
		if !strings.Contains(got, l) {
			t.Fatalf("missing %q in %q", l, got)
		}
	}
	if strings.Contains(got, "javascript") {
		t.Fatalf("non-http URL emitted: %q", got)
	}
}

func TestCountWords(t *testing.T) {
	if CountWords("  a b\n c ") != 3 || CountWords("") != 0 {
		t.Fatal("bad count")
	}
}

func TestRenumber_StrayBacktickDoesNotSpanParagraphs(t *testing.T) {
	in := "Use the `foo command.\n\nSee [7] and `bar`.\n"
	out, order := Renumber(in, func(id int) bool { return id == 7 })
	if out != "Use the `foo command.\n\nSee [1] and `bar`.\n" || !reflect.DeepEqual(order, []int{7}) {
		t.Fatalf("got %q %v", out, order)
	}
	out, order = Renumber(in, func(int) bool { return false })
	if out != "Use the `foo command.\n\nSee  and `bar`.\n" || len(order) != 0 {
		t.Fatalf("got %q %v", out, order)
	}
}

func TestRenumber_InlineSpanAtLineStartIsNotFence(t *testing.T) {
	in := "```x``` inline\nSee [7].\n"
	out, order := Renumber(in, func(id int) bool { return id == 7 })
	if out != "```x``` inline\nSee [1].\n" || !reflect.DeepEqual(order, []int{7}) {
		t.Fatalf("got %q %v", out, order)
	}
	out, _ = Renumber(in, func(int) bool { return false })
	if out != "```x``` inline\nSee.\n" {
		t.Fatalf("got %q", out)
	}
}

func TestFilterCitations_KeepsIDs(t *testing.T) {
	got := FilterCitations("a [5, 7] b [9] c `[7]`", func(id int) bool { return id == 7 })
	if got != "a [7] b  c `[7]`" {
		t.Fatalf("got %q", got)
	}
}
