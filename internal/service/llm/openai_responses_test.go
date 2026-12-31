package llm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// responsesClient is a client of OpenAI's own server, here srv.
func responsesClient(url string) *OpenAIClient {
	c := NewOpenAIClient("key", url)
	c.responsesAPI = true
	return c
}

const reasoningItem = `{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"xyz"}`
const callItem = `{"type":"function_call","id":"fc_1","call_id":"c1","name":"search","arguments":"{\"query\":\"owner\"}","status":"completed"}`

const responsesCall = `event: response.created
data: {"type":"response.created","response":{"id":"resp_1","output":[]}}

event: response.output_item.done
data: {"type":"response.output_item.done","output_index":0,"item":` + reasoningItem + `}

event: response.output_item.done
data: {"type":"response.output_item.done","output_index":1,"item":` + callItem + `}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[` + reasoningItem + `,` + callItem + `]}}

`

const responsesAnswer = `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"m0","phase":"commentary"}}

data: {"type":"response.output_text.delta","output_index":0,"delta":"Thinking aloud."}

data: {"type":"response.output_item.added","output_index":1,"item":{"type":"message","id":"m1","phase":"final_answer"}}

data: {"type":"response.output_text.delta","output_index":1,"delta":"Team "}

data: {"type":"response.output_text.delta","output_index":1,"delta":"Heron."}

data: {"type":"response.completed","response":{"id":"resp_2","status":"completed","output":[]}}

`

func TestResponses_ToolCallsAndTheirResults(t *testing.T) {
	srv := newSSEServer(t, responsesCall, responsesAnswer)
	c := responsesClient(srv.URL)
	opts := Options{Model: "gpt-5.5-2026-04-23", Temperature: 0.2, MaxTokens: 4096, Tools: []Tool{searchTool}}
	msgs := []Message{{Role: "system", Content: "Be exact."}, {Role: "assistant", Content: "Hello."}, {Role: "user", Content: "Who owns it?"}}

	reply := readAll(t, c, msgs, opts)
	if !reflect.DeepEqual(reply.ToolCalls, []ToolCall{{ID: "c1", Name: "search", Arguments: `{"query":"owner"}`}}) {
		t.Fatalf("calls = %+v", reply.ToolCalls)
	}
	opts.ToolChoice = ToolChoiceNone
	msgs = append(msgs, reply, Message{Role: "tool", ToolCallID: "c1", Content: "Team Heron owns it."})
	if got := readAll(t, c, msgs, opts); got.Content != "Team Heron." || got.ToolCalls != nil {
		t.Fatalf("answer = %+v, want it without the commentary", got)
	}

	if srv.paths[0] != "/responses" {
		t.Errorf("asked %s", srv.paths[0])
	}
	want(t, "request", srv.bodies[0], `{
		"model":"gpt-5.5-2026-04-23","stream":true,"store":false,"max_output_tokens":16384,
		"include":["reasoning.encrypted_content"],
		"input":[{"role":"system","content":"Be exact."},{"role":"assistant","content":"Hello."},{"role":"user","content":"Who owns it?"}],
		"tools":[{"type":"function","name":"search","description":"Searches.","parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}]}`)
	want(t, "tool_choice", srv.bodies[1]["tool_choice"], `"none"`)
	want(t, "what goes back", srv.bodies[1]["input"].([]any)[3:], `[`+reasoningItem+`,`+callItem+`,
		{"type":"function_call_output","call_id":"c1","output":"Team Heron owns it."}]`)
}

func TestResponses_ClassicModelsKeepTheirSettings(t *testing.T) {
	srv := newSSEServer(t, responsesAnswer)
	msgs := []Message{
		{Role: "user", Content: "Who owns it?"},
		{Role: "assistant", Content: "Let me look.", ToolCalls: []ToolCall{{ID: "c1", Name: "search", Arguments: "{}"}}}, // another provider's
		{Role: "tool", ToolCallID: "c1", Content: "Team Heron."},
	}
	readAll(t, responsesClient(srv.URL), msgs, Options{Model: "gpt-4o-mini", Temperature: 0.2, MaxTokens: 100, Tools: []Tool{searchTool}})
	body := srv.bodies[0]
	if body["temperature"] != 0.2 || body["max_output_tokens"] != 100.0 || body["include"] != nil {
		t.Errorf("request = %v", body)
	}
	want(t, "input", body["input"], `[{"role":"user","content":"Who owns it?"},{"role":"assistant","content":"Let me look."},
		{"type":"function_call","call_id":"c1","name":"search","arguments":"{}"},
		{"type":"function_call_output","call_id":"c1","output":"Team Heron."}]`)
}

func TestResponses_OnlyForToolsOnOpenAIsOwnServer(t *testing.T) {
	for url, own := range map[string]bool{"": true, "https://api.openai.com/v1": true, "https://eu.api.openai.com/v1/": true, "http://localhost:8000/v1": false, "https://api.openai.com.example.org/v1": false} {
		if got := NewOpenAIClient("k", url).responsesAPI; got != own {
			t.Errorf("%q: Responses API = %v", url, got)
		}
	}
	if NewDeepSeekClient("k", "", "").responsesAPI {
		t.Error("DeepSeek has no Responses API")
	}
	srv := newSSEServer(t, plainAnswer)
	readAll(t, responsesClient(srv.URL), []Message{{Role: "user", Content: "Hi"}}, Options{})
	if srv.paths[0] != "/chat/completions" {
		t.Errorf("a chat without tools asked %s", srv.paths[0])
	}
}

func TestResponses_Errors(t *testing.T) {
	ask := func(url string) error {
		stream, err := responsesClient(url).ChatStream(context.Background(), []Message{{Role: "user", Content: "q"}}, Options{Tools: []Tool{searchTool}})
		if err != nil {
			return err
		}
		for chunk := range stream {
			if chunk.Error != nil {
				return chunk.Error
			}
		}
		return nil
	}
	for name, c := range map[string]struct{ stream, want string }{
		"failed":       {`{"type":"response.failed","response":{"error":{"code":"server_error","message":"it broke"}}}`, "it broke"},
		"error":        {`{"type":"error","code":"x","message":"too busy"}`, "too busy"},
		"nested error": {`{"type":"error","error":{"message":"too many"}}`, "too many"},
		"no answer":    {`{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`, "max_output_tokens"},
		"broken off":   {`{"type":"response.output_text.delta","delta":"Team"}`, "ended early"},
		"cut but fine": {"{\"type\":\"response.output_text.delta\",\"delta\":\"Team\"}\n\ndata: {\"type\":\"response.incomplete\",\"response\":{}}", ""},
	} {
		srv := newSSEServer(t, "data: "+c.stream+"\n\n")
		if err := ask(srv.URL); (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}

	for status, refused := range map[int]bool{400: true, 401: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"message":"tools are not supported","type":"invalid_request_error"}}`)
		}))
		err := ask(srv.URL)
		if err == nil || Refused(err) != refused || !strings.Contains(err.Error(), "tools are not supported") || !strings.Contains(err.Error(), "status code: ") {
			t.Errorf("status %d: %v (refused %v)", status, err, Refused(err))
		}
		srv.Close()
	}
}
