package deepresearch

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
	"github.com/salman/knowledge-base/internal/service/websearch/fetch"
)

// fakeLLM returns scripted replies keyed by a substring of the prompt (all
// message contents joined). When several keys match, the longest wins (ties by
// lexical order), so the choice is deterministic. Each key holds a queue of
// replies; the last one repeats. Unknown prompts error. A key in block waits
// for ctx cancellation.
type fakeLLM struct {
	mu      sync.Mutex
	replies map[string][]string
	block   map[string]bool
	calls   map[string]int
	total   int
}

func newFakeLLM(replies map[string][]string) *fakeLLM {
	return &fakeLLM{replies: replies, block: map[string]bool{}, calls: map[string]int{}}
}

func (f *fakeLLM) Chat(ctx context.Context, msgs []llm.Message, _ llm.Options) (string, error) {
	return f.reply(ctx, msgs)
}

func (f *fakeLLM) reply(ctx context.Context, msgs []llm.Message) (string, error) {
	var sb strings.Builder
	for _, m := range msgs {
		sb.WriteString(m.Content)
		sb.WriteString("\n")
	}
	prompt := sb.String()
	f.mu.Lock()
	f.total++
	key, found := "", false
	for k := range f.replies {
		if !strings.Contains(prompt, k) {
			continue
		}
		if !found || len(k) > len(key) || (len(k) == len(key) && k < key) {
			key, found = k, true
		}
	}
	if found {
		rs := f.replies[key]
		n := f.calls[key]
		f.calls[key]++
		blocked := f.block[key]
		f.mu.Unlock()
		if blocked {
			<-ctx.Done()
			return "", ctx.Err()
		}
		if len(rs) == 0 {
			return "", nil
		}
		if n >= len(rs) {
			n = len(rs) - 1
		}
		return rs[n], nil
	}
	f.mu.Unlock()
	return "", errors.New("fakeLLM: unscripted prompt")
}

// ChatStream replies like Chat, split into two chunks. A scripted reply is
// delivered whole; an unscripted prompt fails the stream before any output.
func (f *fakeLLM) ChatStream(ctx context.Context, msgs []llm.Message, _ llm.Options) (<-chan llm.StreamChunk, error) {
	out, err := f.reply(ctx, msgs)
	if err != nil {
		return nil, err
	}
	ch := make(chan llm.StreamChunk, 3)
	mid := len(out) / 2
	ch <- llm.StreamChunk{Content: out[:mid]}
	ch <- llm.StreamChunk{Content: out[mid:]}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

func (f *fakeLLM) Provider() llm.Provider { return llm.ProviderOpenAI }

func (f *fakeLLM) callsFor(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

func (f *fakeLLM) totalCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.total
}

type fakeWeb struct {
	mu      sync.Mutex
	results map[string][]websearch.Result // by query; "" is the default
	err     error
	queries []string
}

func (f *fakeWeb) Name() string { return "Brave" }

func (f *fakeWeb) Search(_ context.Context, q string, _ websearch.Options) ([]websearch.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	if f.err != nil {
		return nil, f.err
	}
	if r, ok := f.results[q]; ok {
		return r, nil
	}
	return f.results[""], nil
}

type fakeKB struct {
	mu    sync.Mutex
	hits  []KBHit
	err   error
	calls int
	topKs []int
}

func (f *fakeKB) Search(_ context.Context, _ string, _ []string, topK int) ([]KBHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.topKs = append(f.topKs, topK)
	return f.hits, f.err
}

type fakeFetcher struct {
	mu    sync.Mutex
	pages map[string]*fetch.Page
	calls []string
}

func (f *fakeFetcher) Fetch(_ context.Context, url string) (*fetch.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, url)
	if p, ok := f.pages[url]; ok {
		return p, nil
	}
	return nil, errors.New("fakeFetcher: not found")
}

// fakeRanker scores passages by descending position (a passthrough order).
type fakeRanker struct{}

func (fakeRanker) Score(_ context.Context, _ string, passages []string) []float64 {
	out := make([]float64, len(passages))
	for i := range out {
		out[i] = float64(len(passages) - i)
	}
	return out
}

type recEvent struct {
	Type string
	Data any
}

type recEmitter struct {
	mu     sync.Mutex
	events []recEvent
}

func (r *recEmitter) Emit(_ context.Context, typ string, data any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, recEvent{typ, data})
}

func (r *recEmitter) types() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.events))
	for i, e := range r.events {
		out[i] = e.Type
	}
	return out
}

func (r *recEmitter) first(typ string) (any, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.Type == typ {
			return e.Data, true
		}
	}
	return nil, false
}

func (r *recEmitter) all(typ string) []any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []any
	for _, e := range r.events {
		if e.Type == typ {
			out = append(out, e.Data)
		}
	}
	return out
}
