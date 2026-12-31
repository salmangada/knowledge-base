package service

import (
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
)

func TestStripCitations(t *testing.T) {
	cases := map[string]string{
		"Refunds take 14 days [3].":                "Refunds take 14 days.",
		"Both apply [1][2], [4]. Next.":            "Both apply. Next.",
		"A range [1-3] and a list [1, 2].":         "A range and a list.",
		"See [1](https://example.com) for more.":   "See [1](https://example.com) for more.",
		"Use `items[0]` here [2].":                 "Use `items[0]` here.",
		"```go\nx := a[1]\n```\nThat is it [1].":   "```go\nx := a[1]\n```\nThat is it.",
		"```\nunfinished a[1]":                     "```\nunfinished a[1]",
		"In 2024 [the policy] changed to [12345].": "In 2024 [the policy] changed to [12345].",
	}
	for in, want := range cases {
		if got := stripCitations(in); got != want {
			t.Errorf("stripCitations(%q) = %q, want %q", in, got, want)
		}
	}
}

// turns makes saved messages from question, answer, question, answer…; an
// empty string leaves that message out.
func turns(texts ...string) []*models.Message {
	var out []*models.Message
	for i, s := range texts {
		role := models.RoleUser
		if i%2 == 1 {
			role = models.RoleAssistant
		}
		if s != "-" {
			out = append(out, &models.Message{Role: role, Content: s})
		}
	}
	return out
}

func contents(h []llm.Message) string {
	var parts []string
	for _, m := range h {
		parts = append(parts, m.Role+":"+m.Content)
	}
	return strings.Join(parts, "|")
}

func TestModelHistory_AnswersLoseCitationsAndFollowups(t *testing.T) {
	msgs := turns("what about item [2]?", "It ships [1].\n\n:::followups\n- More?")
	if got := contents(modelHistory(msgs, 0)); got != "user:what about item [2]?|assistant:It ships." {
		t.Fatalf("history = %q", got)
	}
	if !strings.Contains(msgs[1].Content, "[1]") {
		t.Fatal("the saved message must not change")
	}
}

func TestModelHistory_LeavesOutQuestionsWithoutAnAnswer(t *testing.T) {
	msgs := turns("q1", "a1", "failed", "", "crashed", "-", "q2", "a2")
	if got := contents(modelHistory(msgs, 0)); got != "user:q1|assistant:a1|user:q2|assistant:a2" {
		t.Fatalf("history = %q", got)
	}
}

func TestModelHistory_StartsWithAQuestion(t *testing.T) {
	if got := contents(modelHistory(turns("-", "a0", "q1", "a1"), 0)); got != "user:q1|assistant:a1" {
		t.Fatalf("history = %q", got)
	}
}

func TestModelHistory_Budget(t *testing.T) {
	long := strings.Repeat("word ", 400) // 2000 chars
	msgs := turns("q1", long, "q2", long, "q3", long)

	h := modelHistory(msgs, 3000)
	if len(h) != 4 || h[0].Content != "q2" || h[2].Content != "q3" {
		t.Fatalf("kept %d messages (%s…), want the last two rounds", len(h), h[0].Content)
	}
	if h[3].Content != strings.TrimSpace(long) && h[3].Content != long {
		t.Error("the last answer must stay whole")
	}
	if n := len(h[1].Content); n >= len(long) || n < 500 {
		t.Errorf("the older answer has %d chars, want it shortened to what is left", n)
	}
	if h := modelHistory(msgs, 100); len(h) != 2 || len(h[1].Content) < 1900 {
		t.Error("the last round is kept whole even over budget")
	}
	if h := modelHistory(msgs, 0); len(h) != 6 {
		t.Errorf("budget 0 means no limit, kept %d", len(h))
	}
}

func TestTruncate_KeepsWholeCharacters(t *testing.T) {
	if got := truncate("aéé", 2); got != "a..." {
		t.Fatalf("truncate = %q, want no half character", got)
	}
}
