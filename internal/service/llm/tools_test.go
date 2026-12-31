package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	openai "github.com/sashabaranov/go-openai"
)

var searchTool = Tool{
	Name:        "search",
	Description: "Searches.",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`),
}

// sseServer answers each request with the next stream and records the
// requests' paths and bodies.
type sseServer struct {
	*httptest.Server
	paths  []string
	bodies []map[string]any
}

func newSSEServer(t *testing.T, streams ...string) *sseServer {
	t.Helper()
	s := &sseServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(data, &body); err != nil {
			t.Errorf("request is not JSON: %s", data)
		}
		s.paths, s.bodies = append(s.paths, r.URL.Path), append(s.bodies, body)
		if len(s.bodies) > len(streams) {
			t.Errorf("request %d was not expected", len(s.bodies))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, streams[len(s.bodies)-1])
	}))
	t.Cleanup(s.Close)
	return s
}

// readAll returns a stream as one assistant message.
func readAll(t *testing.T, c Client, msgs []Message, opts Options) Message {
	t.Helper()
	stream, err := c.ChatStream(context.Background(), msgs, opts)
	if err != nil {
		t.Fatal(err)
	}
	reply := Message{Role: "assistant"}
	done := false
	for chunk := range stream {
		if chunk.Error != nil {
			t.Fatal(chunk.Error)
		}
		reply.Content += chunk.Content
		if len(chunk.ToolCalls) > 0 {
			reply.ToolCalls, reply.ProviderData = chunk.ToolCalls, chunk.ProviderData
		}
		done = done || chunk.Done
	}
	if !done {
		t.Fatal("the stream did not say it was done")
	}
	return reply
}

// want compares part of a request with its JSON.
func want(t *testing.T, what string, got any, wantJSON string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(wantJSON), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, w) {
		g, _ := json.Marshal(got)
		t.Errorf("%s =\n%s\nwant\n%s", what, g, wantJSON)
	}
}

const twoCalls = `data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"I need "}}]}

data: {"choices":[{"index":0,"delta":{"reasoning_content":"the owner."}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"search","arguments":""}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"query\":"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"owner\"}"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"c2","type":"function","function":{"name":"search","arguments":"{\"query\":\"site\"}"}}]}}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]

`

const plainAnswer = `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"Team "}}]}

data: {"choices":[{"index":0,"delta":{"content":"Heron."},"finish_reason":"stop"}]}

data: [DONE]

`

func TestChatStream_ToolCallsAndTheirResults(t *testing.T) {
	srv := newSSEServer(t, twoCalls, plainAnswer)
	c := Traced(NewDeepSeekClient("key", srv.URL, ""))
	msgs := []Message{{Role: "system", Content: "Be exact."}, {Role: "user", Content: "Who owns it?"}}

	reply := readAll(t, c, msgs, Options{Tools: []Tool{searchTool}})
	calls := []ToolCall{{ID: "c1", Name: "search", Arguments: `{"query":"owner"}`}, {ID: "c2", Name: "search", Arguments: `{"query":"site"}`}}
	if !reflect.DeepEqual(reply.ToolCalls, calls) {
		t.Fatalf("calls = %+v", reply.ToolCalls)
	}

	msgs = append(msgs, reply,
		Message{Role: "tool", ToolCallID: "c1", Content: "Team Heron owns it."},
		Message{Role: "tool", ToolCallID: "c2", Content: "Nothing."})
	if got := readAll(t, c, msgs, Options{Tools: []Tool{searchTool}, ToolChoice: ToolChoiceNone}); got.Content != "Team Heron." || got.ToolCalls != nil {
		t.Fatalf("answer = %+v", got)
	}

	first, second := srv.bodies[0], srv.bodies[1]
	tools := `[{"type":"function","function":{"name":"search","description":"Searches.","parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}}]`
	want(t, "tools", first["tools"], tools)
	if first["tool_choice"] != nil {
		t.Errorf("tool_choice = %v, want the model to choose", first["tool_choice"])
	}
	want(t, "tools of the last call", second["tools"], tools)
	want(t, "tool_choice", second["tool_choice"], `"none"`)
	sent := second["messages"].([]any)
	call := sent[2].(map[string]any)
	want(t, "calls sent back", call["tool_calls"], `[
		{"id":"c1","type":"function","function":{"name":"search","arguments":"{\"query\":\"owner\"}"}},
		{"id":"c2","type":"function","function":{"name":"search","arguments":"{\"query\":\"site\"}"}}]`)
	if call["reasoning_content"] != "I need the owner." {
		t.Errorf("reasoning sent back = %v", call["reasoning_content"])
	}
	want(t, "result", sent[3], `{"role":"tool","tool_call_id":"c1","content":"Team Heron owns it."}`)
}

// DeepSeek refuses tools when an assistant message has no reasoning, and the
// saved chat has none.
func TestChatStream_DeepSeekHistoryHasReasoning(t *testing.T) {
	msgs := []Message{{Role: "user", Content: "Hi"}, {Role: "assistant", Content: "Hello."}, {Role: "user", Content: "Who owns it?"}}
	srv := newSSEServer(t, plainAnswer, plainAnswer)
	c := NewDeepSeekClient("key", srv.URL, "")
	readAll(t, c, msgs, Options{Tools: []Tool{searchTool}})
	readAll(t, c, msgs, Options{})
	want(t, "with tools", srv.bodies[0]["messages"].([]any)[1], `{"role":"assistant","content":"Hello.","reasoning_content":" "}`)
	want(t, "without", srv.bodies[1]["messages"].([]any)[1], `{"role":"assistant","content":"Hello."}`)

	srv = newSSEServer(t, plainAnswer)
	readAll(t, NewOpenAIClient("key", srv.URL), msgs, Options{Tools: []Tool{searchTool}})
	want(t, "other servers", srv.bodies[0]["messages"].([]any)[1], `{"role":"assistant","content":"Hello."}`)
}

func TestAddToolCalls_ServersThatLeaveOutTheIndex(t *testing.T) {
	part := func(id, name, args string) []openai.ToolCall {
		return []openai.ToolCall{{ID: id, Function: openai.FunctionCall{Name: name, Arguments: args}}}
	}
	var calls []ToolCall
	for _, d := range [][]openai.ToolCall{part("a", "search", ""), part("", "", "{}"), part("b", "search", "[]")} {
		calls = addToolCalls(calls, d)
	}
	if !reflect.DeepEqual(calls, []ToolCall{{ID: "a", Name: "search", Arguments: "{}"}, {ID: "b", Name: "search", Arguments: "[]"}}) {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestChatStream_WithoutToolsTheRequestIsUnchanged(t *testing.T) {
	srv := newSSEServer(t, plainAnswer)
	readAll(t, NewOpenAIClient("key", srv.URL), []Message{{Role: "user", Content: "Hi"}}, Options{Model: "gpt-4o-mini"})
	want(t, "request", srv.bodies[0], `{"model":"gpt-4o-mini","stream":true,"messages":[{"role":"user","content":"Hi"}]}`)
}

func TestSupportsTools(t *testing.T) {
	for _, c := range []struct {
		client Client
		want   bool
	}{
		{NewOpenAIClient("k", ""), true},
		{NewDeepSeekClient("k", "", ""), true},
		{Traced(NewDeepSeekClient("k", "", "")), true},
		{NewClaudeClient("k"), false},
		{Traced(NewClaudeClient("k")), false},
		{NewGeminiClient("k", "", ""), false},
		{NewOllamaClient("", ""), false},
		{nil, false},
	} {
		if got := SupportsTools(c.client); got != c.want {
			t.Errorf("%T: supports tools = %v", c.client, got)
		}
	}
}

func TestRefused(t *testing.T) {
	for status, wanted := range map[int]bool{400: true, 404: true, 422: true, 401: false, 429: false, 500: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"message":"tools are not supported"}}`)
		}))
		_, err := NewOpenAIClient("k", srv.URL).ChatStream(context.Background(), []Message{{Role: "user", Content: "q"}}, Options{Tools: []Tool{searchTool}})
		if err == nil || Refused(err) != wanted {
			t.Errorf("status %d: refused = %v (%v)", status, Refused(err), err)
		}
		srv.Close()
	}
}

func TestTraced_LogsTheToolsAndCalls(t *testing.T) {
	buf := captureLog(t)
	msgs := []Message{{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Name: "search", Arguments: `{"query":"x"}`}}}, {Role: "tool", ToolCallID: "c1", Content: strings.Repeat("y", 50)}}
	SetLogging(LogFull, 10)
	_, _ = Traced(&logStub{}).ChatStream(context.Background(), msgs, Options{Tools: []Tool{searchTool}})
	entry := logLines(t, buf, "LLM call")[0]
	want(t, "tools", entry["tools"], `["search"]`)
	query := entry["query"].([]any)
	if call := query[0].(map[string]any)["tool_calls"]; call == nil {
		t.Errorf("the call is not logged: %v", query[0])
	}
	if got := query[1].(map[string]any); got["tool_call_id"] != "c1" || !strings.Contains(got["content"].(string), "40 more chars") {
		t.Errorf("result = %v", got)
	}
}
