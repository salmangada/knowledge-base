package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var testShape = &JSONSchema{Name: "reply", Schema: json.RawMessage(`{"type":"object"}`)}

// sentBody runs one Chat against a fake server and returns the request body.
func sentBody(t *testing.T, reply string, chat func(url string) error) map[string]any {
	t.Helper()
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	if err := chat(srv.URL); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestJSONSchema_SentByEachProvider(t *testing.T) {
	msgs := []Message{{Role: "user", Content: "hi"}}
	ctx := context.Background()
	openaiReply := `{"choices":[{"message":{"content":"{}"}}]}`

	body := sentBody(t, openaiReply, func(url string) error {
		c := NewOpenAIClientWithModel("k", url, "gpt-4o-mini")
		c.officialAPI = true
		_, err := c.Chat(ctx, msgs, Options{JSONSchema: testShape})
		return err
	})
	format, _ := body["response_format"].(map[string]any)
	shape, _ := format["json_schema"].(map[string]any)
	if format["type"] != "json_schema" || shape["strict"] != true || shape["name"] != "reply" || shape["schema"] == nil {
		t.Fatalf("openai: %v", body)
	}

	// Compatible servers (and DeepSeek) often refuse it, so they get the prompt only.
	body = sentBody(t, openaiReply, func(url string) error {
		_, err := NewOpenAIClientWithModel("k", url, "m").Chat(ctx, msgs, Options{JSONSchema: testShape})
		return err
	})
	if body["response_format"] != nil {
		t.Fatalf("compatible server: %v", body)
	}

	body = sentBody(t, `{"message":{"content":"{}"},"done":true}`, func(url string) error {
		_, err := NewOllamaClient(url, "m").Chat(ctx, msgs, Options{JSONSchema: testShape})
		return err
	})
	if body["format"] == nil {
		t.Fatalf("ollama: %v", body)
	}

	gc := buildGeminiRequest(msgs, Options{JSONSchema: testShape}).GenerationConfig
	if gc == nil || gc.ResponseMIMEType != "application/json" || gc.ResponseJSONSchema == nil {
		t.Fatalf("gemini: %+v", gc)
	}
}

func TestRefused_GeminiBadRequest(t *testing.T) {
	if !Refused(&GeminiError{HTTPStatus: 400}) || Refused(&GeminiError{HTTPStatus: 400, KeyRejected: true}) || Refused(&GeminiError{HTTPStatus: 429}) {
		t.Fatal("only a rejected request counts as refused")
	}
}

func TestPrivatePrompts_NeverLogged(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(io.Discard)
	SetLogging(LogFull, 0)

	sentBody(t, `{"message":{"content":"ok"},"done":true}`, func(url string) error {
		c := Traced(NewOllamaClient(url, "m"))
		_, err := c.Chat(WithPrivatePrompts(context.Background()), []Message{{Role: "user", Content: "secret resume"}}, Options{})
		return err
	})
	if got := buf.String(); strings.Contains(got, "secret resume") || !strings.Contains(got, `"chars":13`) {
		t.Fatalf("log: %s", got)
	}
}
