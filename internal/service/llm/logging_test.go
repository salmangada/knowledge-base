package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/trace"
)

type logStub struct {
	reply  string
	chunks []StreamChunk
}

func (s *logStub) Provider() Provider { return ProviderOpenAI }
func (s *logStub) Chat(context.Context, []Message, Options) (string, error) {
	if s.reply == "" {
		return "", errors.New("boom")
	}
	return s.reply, nil
}
func (s *logStub) ChatStream(context.Context, []Message, Options) (<-chan StreamChunk, error) {
	ch := make(chan StreamChunk, len(s.chunks))
	for _, c := range s.chunks {
		ch <- c
	}
	close(ch)
	return ch, nil
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
		SetLogging(LogFull, 0)
	})
	return &buf
}

// logLines returns the logged lines with the given label, each decoded from
// its JSON, and checks that every entry is a single line.
func logLines(t *testing.T, buf *bytes.Buffer, prefix string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimRight(buf.String(), "\n"), "\n") {
		i := strings.Index(line, prefix+" {")
		if i < 0 {
			continue
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(line[i+len(prefix)+1:]), &v); err != nil {
			t.Fatalf("not one JSON line: %q (%v)", line, err)
		}
		out = append(out, v)
	}
	return out
}

func TestTraced_FullModeLogsOneJSONLinePerCallAndNoReply(t *testing.T) {
	buf := captureLog(t)
	SetLogging(LogFull, 0)
	ctx := trace.WithID(context.Background(), "abc123")
	c := Traced(&logStub{reply: "Northwind Cloud"})

	out, err := c.Chat(ctx, []Message{{Role: "system", Content: "Be exact.\nAlways."}, {Role: "user", Content: "Where does he work?"}}, Options{Model: "gpt-4o-mini", MaxTokens: 256})
	if err != nil || out != "Northwind Cloud" {
		t.Fatalf("wrapper must pass the call through: %q %v", out, err)
	}
	if strings.Count(buf.String(), "\n") != 1 || !strings.HasPrefix(buf.String(), "[req=abc123] LLM call {") {
		t.Fatalf("want exactly one call line with the trace ID:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "Northwind Cloud") {
		t.Fatalf("the reply must not be logged:\n%s", buf.String())
	}
	call := logLines(t, buf, "LLM call")[0]
	if call["llm"] != "openai/gpt-4o-mini" || call["kind"] != "chat" || call["max_tokens"] != float64(256) {
		t.Fatalf("call fields: %v", call)
	}
	q := call["query"].([]any)
	if len(q) != 2 || q[0].(map[string]any)["role"] != "system" || q[0].(map[string]any)["content"] != "Be exact.\nAlways." {
		t.Fatalf("query must hold every message in full: %v", q)
	}
}

func TestTraced_StreamPassesThroughAndSummaryHidesText(t *testing.T) {
	buf := captureLog(t)
	SetLogging(LogSummary, 0)
	c := Traced(&logStub{chunks: []StreamChunk{{Content: "secret "}, {Content: "answer"}, {Done: true}}})

	ch, err := c.ChatStream(context.Background(), []Message{{Role: "user", Content: "private prompt"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for chunk := range ch {
		got.WriteString(chunk.Content)
	}
	if got.String() != "secret answer" {
		t.Fatalf("stream must pass through unchanged: %q", got.String())
	}
	if strings.Contains(buf.String(), "private prompt") || strings.Contains(buf.String(), "secret") {
		t.Fatalf("summary mode logs no text:\n%s", buf.String())
	}
	calls := logLines(t, buf, "LLM call")
	if len(calls) != 1 || calls[0]["kind"] != "stream" || calls[0]["chars"] != float64(14) || calls[0]["query"] != nil {
		t.Fatalf("summary mode: one call line without query:\n%s", buf.String())
	}
}

func TestTraced_ClipsLongMessagesAndOffLogsNothing(t *testing.T) {
	buf := captureLog(t)
	SetLogging(LogFull, 10)
	_, _ = Traced(&logStub{reply: "x"}).Chat(context.Background(), []Message{{Role: "user", Content: strings.Repeat("x", 50)}}, Options{})
	content := logLines(t, buf, "LLM call")[0]["query"].([]any)[0].(map[string]any)["content"].(string)
	if !strings.HasPrefix(content, strings.Repeat("x", 10)) || !strings.Contains(content, "[40 more chars not logged]") {
		t.Fatalf("long messages must be clipped: %q", content)
	}

	buf.Reset()
	SetLogging(LogOff, 0)
	_, _ = Traced(&logStub{reply: "x"}).Chat(context.Background(), nil, Options{})
	if buf.Len() != 0 {
		t.Fatalf("off mode must log nothing: %q", buf.String())
	}
}

func TestTraced_IsIdempotentAndResolversWrap(t *testing.T) {
	c := Traced(&logStub{reply: "x"})
	if Traced(c) != c || Traced(nil) != nil {
		t.Fatal("Traced must not double-wrap or wrap nil")
	}
	got := Resolve(map[Provider]Client{ProviderOpenAI: &logStub{reply: "x"}}, "openai")
	if _, ok := got.(*tracedClient); !ok {
		t.Fatalf("resolvers must return traced clients, got %T", got)
	}
}
