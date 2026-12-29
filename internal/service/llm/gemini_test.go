package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildGeminiRequest(t *testing.T) {
	req := buildGeminiRequest([]Message{
		{Role: "system", Content: "Be brief."},
		{Role: "system", Content: "Cite sources."},
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "hello"},
		{Role: "user", Content: "first"},
		{Role: "user", Content: "second"},
	}, Options{Temperature: 0.2, MaxTokens: 256})

	if req.SystemInstruction == nil || req.SystemInstruction.Parts[0].Text != "Be brief.\n\nCite sources." {
		t.Fatalf("system instruction: %+v", req.SystemInstruction)
	}
	if len(req.Contents) != 3 {
		t.Fatalf("contents: %+v", req.Contents)
	}
	roles := []string{req.Contents[0].Role, req.Contents[1].Role, req.Contents[2].Role}
	if strings.Join(roles, ",") != "user,model,user" {
		t.Fatalf("roles %v", roles)
	}
	if got := req.Contents[2].Parts[0].Text; got != "first\n\nsecond" {
		t.Fatalf("merged turn %q", got)
	}
	gc := req.GenerationConfig
	if gc == nil || gc.Temperature == nil || *gc.Temperature != 0.2 {
		t.Fatalf("temperature: %+v", gc)
	}
	if gc.MaxOutputTokens != geminiMinOutputTokens {
		t.Fatalf("small budgets are raised so thinking can't use them up: %d", gc.MaxOutputTokens)
	}

	plain := buildGeminiRequest([]Message{{Role: "user", Content: "q"}}, Options{})
	if plain.GenerationConfig != nil || plain.SystemInstruction != nil {
		t.Fatalf("no options, no config: %+v", plain)
	}
}

func geminiServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body map[string]any)) *GeminiClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "g-key" {
			t.Errorf("key header %q", r.Header.Get("x-goog-api-key"))
		}
		if strings.Contains(r.URL.RawQuery, "key=") {
			t.Errorf("key must not be in the URL: %s", r.URL)
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		handler(w, r, body)
	}))
	t.Cleanup(srv.Close)
	return NewGeminiClient("g-key", srv.URL, "gemini-test")
}

func TestGeminiChat(t *testing.T) {
	c := geminiServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		if r.URL.Path != "/models/gemini-other:generateContent" {
			t.Errorf("path %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"candidates":[{"content":{"role":"model","parts":[
			{"text":"thinking…","thought":true},{"text":"Hello "},{"text":"there"}]},"finishReason":"STOP"}]}`)
	})
	got, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{Model: "gemini-other"})
	if err != nil || got != "Hello there" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestGeminiChatEmptyAnswers(t *testing.T) {
	cases := []struct{ body, want string }{
		{`{"promptFeedback":{"blockReason":"SAFETY"}}`, "blocked the prompt (SAFETY)"},
		{`{"candidates":[{"content":{"parts":[]},"finishReason":"MAX_TOKENS"}]}`, "whole output budget"},
		{`{"candidates":[{"content":{"parts":[]},"finishReason":"RECITATION"}]}`, "RECITATION"},
	}
	for _, tc := range cases {
		c := geminiServer(t, func(w http.ResponseWriter, _ *http.Request, _ map[string]any) { fmt.Fprint(w, tc.body) })
		_, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "q"}}, Options{})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v", tc.body, err)
		}
	}
}

func TestGeminiErrors(t *testing.T) {
	cases := []struct {
		status      int
		body        string
		keyRejected bool
	}{
		{400, `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`, true},
		{403, `{"error":{"code":403,"message":"Permission denied","status":"PERMISSION_DENIED"}}`, true},
		{404, `{"error":{"code":404,"message":"models/x is not found","status":"NOT_FOUND"}}`, false},
		{429, `{"error":{"code":429,"message":"Quota exceeded","status":"RESOURCE_EXHAUSTED"}}`, false},
	}
	for _, tc := range cases {
		c := geminiServer(t, func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		})
		_, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "q"}}, Options{})
		var ge *GeminiError
		if !errors.As(err, &ge) {
			t.Fatalf("%d: %v", tc.status, err)
		}
		if ge.HTTPStatus != tc.status || ge.KeyRejected != tc.keyRejected {
			t.Errorf("%d: %+v", tc.status, ge)
		}
		if strings.Contains(err.Error(), "g-key") {
			t.Errorf("error leaks the key: %v", err)
		}
	}
}

func TestGeminiChatStream(t *testing.T) {
	c := geminiServer(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		if r.URL.Path != "/models/gemini-test:streamGenerateContent" || r.URL.Query().Get("alt") != "sse" {
			t.Errorf("url %s", r.URL)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, part := range []string{
			`{"candidates":[{"content":{"parts":[{"text":"plan","thought":true}]}}]}`,
			`{"candidates":[{"content":{"parts":[{"text":"Hel"}]}}]}`,
			`{"candidates":[{"content":{"parts":[{"text":"lo"}]},"finishReason":"STOP"}]}`,
		} {
			fmt.Fprintf(w, "data: %s\r\n\r\n", part)
		}
	})
	ch, err := c.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	done := false
	for chunk := range ch {
		if chunk.Error != nil {
			t.Fatal(chunk.Error)
		}
		text.WriteString(chunk.Content)
		done = done || chunk.Done
	}
	if text.String() != "Hello" || !done {
		t.Fatalf("got %q done=%v", text.String(), done)
	}
}

func TestGeminiChatStreamBlocked(t *testing.T) {
	c := geminiServer(t, func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		fmt.Fprint(w, "data: {\"promptFeedback\":{\"blockReason\":\"SAFETY\"}}\n\n")
	})
	ch, err := c.ChatStream(context.Background(), []Message{{Role: "user", Content: "q"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var last StreamChunk
	for chunk := range ch {
		last = chunk
	}
	if last.Error == nil || !strings.Contains(last.Error.Error(), "SAFETY") || !last.Done {
		t.Fatalf("last chunk %+v", last)
	}
}

func TestGeminiInFallbackOrder(t *testing.T) {
	for _, p := range DefaultFallbackOrder {
		if p == ProviderGemini {
			return
		}
	}
	t.Fatal("gemini missing from the fallback order")
}
