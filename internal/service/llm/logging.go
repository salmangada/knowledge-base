package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync/atomic"

	"github.com/salman/knowledge-base/internal/trace"
)

// LogMode controls what model calls write to the log.
type LogMode string

const (
	LogOff     LogMode = "off"     // nothing
	LogSummary LogMode = "summary" // one line per call: provider, model, sizes
	LogFull    LogMode = "full"    // summary plus every prompt message
)

var (
	logMode     atomic.Value // LogMode
	logMaxChars atomic.Int64
	callSeq     atomic.Int64
)

func init() { logMode.Store(LogFull) }

// SetLogging sets how model calls are logged. maxChars > 0 clips each logged
// prompt message to that many characters; 0 logs them whole.
func SetLogging(mode LogMode, maxChars int) {
	switch mode {
	case LogOff, LogSummary, LogFull:
	default:
		mode = LogFull
	}
	logMode.Store(mode)
	logMaxChars.Store(int64(maxChars))
}

func currentMode() LogMode { return logMode.Load().(LogMode) }

// Traced wraps c so each call is logged under the request's trace ID. It is
// idempotent and returns nil for nil.
func Traced(c Client) Client {
	if c == nil {
		return nil
	}
	if _, ok := c.(*tracedClient); ok {
		return c
	}
	return &tracedClient{inner: c}
}

type tracedClient struct{ inner Client }

func (t *tracedClient) Provider() Provider { return t.inner.Provider() }

func (t *tracedClient) SupportsTools() bool { return SupportsTools(t.inner) }

// callCounterKey carries the counter of WithCallCounter.
type callCounterKey struct{}

// WithCallCounter returns a context whose model calls are counted: every
// Chat and ChatStream on a client from ResolveContext adds one.
func WithCallCounter(ctx context.Context) (context.Context, *atomic.Int64) {
	n := new(atomic.Int64)
	return context.WithValue(ctx, callCounterKey{}, n), n
}

// CallCount returns how many model calls the counter of WithCallCounter on
// ctx has seen so far; 0 without one.
func CallCount(ctx context.Context) int64 {
	if n, ok := ctx.Value(callCounterKey{}).(*atomic.Int64); ok {
		return n.Load()
	}
	return 0
}

func countCall(ctx context.Context) {
	if n, ok := ctx.Value(callCounterKey{}).(*atomic.Int64); ok {
		n.Add(1)
	}
}

func (t *tracedClient) Chat(ctx context.Context, messages []Message, opts Options) (string, error) {
	countCall(ctx)
	t.logPrompt(ctx, "chat", messages, opts)
	return t.inner.Chat(ctx, messages, opts)
}

func (t *tracedClient) ChatStream(ctx context.Context, messages []Message, opts Options) (<-chan StreamChunk, error) {
	countCall(ctx)
	t.logPrompt(ctx, "stream", messages, opts)
	return t.inner.ChatStream(ctx, messages, opts)
}

// privatePromptsKey marks a context whose prompts are never logged.
type privatePromptsKey struct{}

// WithPrivatePrompts returns a context whose model calls log only their
// sizes, even in full mode: their prompts hold personal documents.
func WithPrivatePrompts(ctx context.Context) context.Context {
	return context.WithValue(ctx, privatePromptsKey{}, true)
}

// promptLog is the JSON line written per model call. It is one line:
// newlines inside the prompt are escaped by JSON.
type promptLog struct {
	Call        int64     `json:"call"`
	LLM         string    `json:"llm"`
	Kind        string    `json:"kind"`
	Temperature float64   `json:"temperature"`
	MaxTokens   int       `json:"max_tokens,omitempty"`
	Messages    int       `json:"messages"`
	Chars       int       `json:"chars"`
	Tools       []string  `json:"tools,omitempty"` // names of the tools on offer
	Query       []Message `json:"query,omitempty"` // full mode only
}

// logPrompt writes the call's JSON line, with every message in full mode.
func (t *tracedClient) logPrompt(ctx context.Context, kind string, messages []Message, opts Options) {
	mode := currentMode()
	if mode == LogOff {
		return
	}
	model := opts.Model
	if model == "" {
		model = "default"
	}
	entry := promptLog{
		Call: callSeq.Add(1), LLM: string(t.inner.Provider()) + "/" + model, Kind: kind,
		Temperature: opts.Temperature, MaxTokens: opts.MaxTokens, Messages: len(messages),
	}
	for _, m := range messages {
		entry.Chars += len(m.Content)
	}
	for _, tool := range opts.Tools {
		entry.Tools = append(entry.Tools, tool.Name)
	}
	if private, _ := ctx.Value(privatePromptsKey{}).(bool); mode == LogFull && !private {
		entry.Query = make([]Message, len(messages))
		for i, m := range messages {
			m.Content = clipLog(m.Content)
			entry.Query[i] = m
		}
	}
	writeJSONLine(ctx, "LLM call", entry)
}

// writeJSONLine logs label and v as one line of JSON, without HTML escaping
// so prompts stay readable.
func writeJSONLine(ctx context.Context, label string, v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		trace.Logf(ctx, "%s: could not encode log entry: %v", label, err)
		return
	}
	log.Print(trace.Prefix(ctx) + label + " " + strings.TrimRight(b.String(), "\n"))
}

func clipLog(s string) string {
	max := int(logMaxChars.Load())
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !isRuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("\n… [%d more chars not logged]", len(s)-cut)
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }
