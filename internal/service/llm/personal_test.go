package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

type stubClient struct{ p Provider }

func (s stubClient) Chat(context.Context, []Message, Options) (string, error) { return "", nil }
func (s stubClient) ChatStream(context.Context, []Message, Options) (<-chan StreamChunk, error) {
	return nil, nil
}
func (s stubClient) Provider() Provider { return s.p }

func TestResolvePersonal_NeverUsesServerClients(t *testing.T) {
	c, p := ResolvePersonal(context.Background(), []string{}, "")
	if c != nil || p != "" {
		t.Fatalf("expected nil, got %v %q", c, p)
	}
	// WithClients always carries an Ollama client; it must not count.
	ctx := WithClients(context.Background(), map[Provider]Client{ProviderOllama: stubClient{ProviderOllama}})
	for _, req := range []string{"", "auto", "ollama"} {
		if c, p := ResolvePersonal(ctx, []string{}, req); c != nil || p != "" {
			t.Fatalf("req %q: expected nil, got %v %q", req, c, p)
		}
	}
}

func TestResolvePersonal_Order(t *testing.T) {
	ctx := WithClients(context.Background(), map[Provider]Client{
		ProviderOpenAI: stubClient{ProviderOpenAI},
		ProviderClaude: stubClient{ProviderClaude},
	})
	ctx = WithPreferences(ctx, Preferences{DefaultProvider: "claude"})
	personal := []string{"claude", "openai"}

	if _, p := ResolvePersonal(ctx, personal, ""); p != ProviderClaude {
		t.Fatalf("default: got %q", p)
	}
	if _, p := ResolvePersonal(ctx, personal, "openai"); p != ProviderOpenAI {
		t.Fatalf("openai: got %q", p)
	}
	if c, p := ResolvePersonal(ctx, personal, "deepseek"); c != nil || p != "" {
		t.Fatalf("deepseek: got %v %q", c, p)
	}
}

func TestResolvePersonal_AutoFallsBackInOrder(t *testing.T) {
	ctx := WithClients(context.Background(), map[Provider]Client{
		ProviderClaude: stubClient{ProviderClaude},
		ProviderOpenAI: stubClient{ProviderOpenAI},
	})
	if _, p := ResolvePersonal(ctx, []string{"claude"}, "auto"); p != ProviderClaude {
		t.Fatalf("got %q", p)
	}
}

func TestOllama_SendsNumCtx(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = nil
		_ = json.Unmarshal(b, &body)
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"ok"},"done":true}`))
	}))
	defer srv.Close()
	c := NewOllamaClient(srv.URL, "m")
	msgs := []Message{{Role: "user", Content: "hi"}}

	if _, err := c.Chat(context.Background(), msgs, Options{NumCtx: 16384}); err != nil {
		t.Fatal(err)
	}
	opts, _ := body["options"].(map[string]any)
	if opts["num_ctx"] != float64(16384) {
		t.Fatalf("num_ctx = %v", opts["num_ctx"])
	}

	if _, err := c.Chat(context.Background(), msgs, Options{}); err != nil {
		t.Fatal(err)
	}
	if o, ok := body["options"].(map[string]any); ok {
		if _, has := o["num_ctx"]; has {
			t.Fatal("num_ctx should be absent")
		}
	}
}
