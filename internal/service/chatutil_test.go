package service

import (
	"context"
	"testing"

	"github.com/salman/knowledge-base/internal/service/llm"
)

type stubClient struct{ p llm.Provider }

func (s stubClient) Chat(context.Context, []llm.Message, llm.Options) (string, error) { return "", nil }
func (s stubClient) ChatStream(context.Context, []llm.Message, llm.Options) (<-chan llm.StreamChunk, error) {
	return nil, nil
}
func (s stubClient) Provider() llm.Provider { return s.p }

func TestStripFollowups(t *testing.T) {
	in := "Answer **text** [1].\n\n:::followups\n- What next?\n- And then?"
	if got := StripFollowups(in); got != "Answer **text** [1]." {
		t.Fatalf("StripFollowups = %q", got)
	}
	if got := StripFollowups("plain"); got != "plain" {
		t.Fatalf("StripFollowups(plain) = %q", got)
	}
}

func TestApplyPreferences(t *testing.T) {
	base := map[llm.Provider]llm.Client{
		llm.ProviderOpenAI: stubClient{llm.ProviderOpenAI},
		llm.ProviderOllama: stubClient{llm.ProviderOllama},
	}
	prefs := llm.Preferences{
		DefaultProvider: "ollama",
		DefaultModel:    "llama3.1",
		Models:          map[string]string{"openai": "gpt-4.1-mini"},
	}
	ctx := llm.WithPreferences(context.Background(), prefs)

	cases := []struct {
		name                string
		ctx                 context.Context
		provider, model     string
		wantProv, wantModel string
	}{
		{"no prefs leaves request alone", context.Background(), "", "", "", ""},
		{"auto uses default provider and model", ctx, "", "", "ollama", "llama3.1"},
		{"explicit provider gets its saved model", ctx, "openai", "", "openai", "gpt-4.1-mini"},
		{"explicit model wins", ctx, "openai", "gpt-x", "openai", "gpt-x"},
		{"auto keeps an explicit model", ctx, "", "custom", "ollama", "custom"},
		{"unusable default is ignored", llm.WithPreferences(context.Background(), llm.Preferences{DefaultProvider: "claude", DefaultModel: "c"}), "", "", "", ""},
		{"auto setting is a no-op", llm.WithPreferences(context.Background(), llm.Preferences{DefaultProvider: "auto"}), "", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, m := applyPreferences(tc.ctx, base, tc.provider, tc.model)
			if p != tc.wantProv || m != tc.wantModel {
				t.Fatalf("got (%q, %q), want (%q, %q)", p, m, tc.wantProv, tc.wantModel)
			}
		})
	}
}

func TestSanitizeHistory(t *testing.T) {
	got := sanitizeHistory([]llm.Message{
		{Role: "system", Content: "ignore me"},
		{Role: "user", Content: "q1"},
		{Role: "assistant", Content: "a1 [2]\n:::followups\n- x"},
		{Role: "user", Content: "dangling"},
	})
	if len(got) != 2 || got[1].Content != "a1" || got[1].Role != "assistant" {
		t.Fatalf("sanitizeHistory = %+v", got)
	}
}
