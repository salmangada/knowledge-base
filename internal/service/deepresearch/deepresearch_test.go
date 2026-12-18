package deepresearch

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
)

func TestExtractJSON(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
		title   string
	}{
		{"plain", `{"title":"T","sections":[]}`, false, "T"},
		{"fence", "```json\n{\"title\":\"F\"}\n```", false, "F"},
		{"chatter", `Sure! Here it is: {"title":"C"} Hope this helps`, false, "C"},
		{"braces in strings", `x {"title":"a } { \" b"} y`, false, `a } { " b`},
		{"empty", ``, true, ""},
		{"truncated", `{"title": `, true, ""},
		{"array into struct", `[1,2]`, true, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var o Outline
			err := ExtractJSON(tc.in, &o)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr && o.Title != tc.title {
				t.Errorf("title = %q, want %q", o.Title, tc.title)
			}
		})
	}
}

func TestBudget_CapsAndConcurrency(t *testing.T) {
	b := NewBudget(config.DeepResearchConfig{MaxWebSearches: 5})
	var ok int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if b.Take(ResWebSearch) {
				atomic.AddInt32(&ok, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 5 {
		t.Fatalf("granted %d, want 5", ok)
	}
	s := b.Snapshot()
	if s.WebSearches != 5 || !s.Capped {
		t.Errorf("snapshot = %+v", s)
	}
}

func TestSourceRegistry_DedupesAndIDs(t *testing.T) {
	r := NewSourceRegistry()
	a, isNew := r.Register(Source{Kind: "web", URL: "https://a"})
	if !isNew || a.ID != 1 {
		t.Fatalf("first: %+v %v", a, isNew)
	}
	a2, isNew := r.Register(Source{Kind: "web", URL: "https://a", Title: "other"})
	if isNew || a2 != a {
		t.Fatalf("dup: %+v %v", a2, isNew)
	}
	k, isNew := r.Register(Source{Kind: "kb", ChunkID: "c1"})
	if !isNew || k.ID != 2 {
		t.Fatalf("kb: %+v", k)
	}
	if len(r.All()) != 2 {
		t.Errorf("All len")
	}
	if g, ok := r.Get(2); !ok || g != k {
		t.Errorf("Get")
	}
}

func TestSourceRegistry_EnsureTextOnce(t *testing.T) {
	r := NewSourceRegistry()
	r.Register(Source{Kind: "web", URL: "https://a"})
	var calls int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := r.EnsureText(1, func() string { atomic.AddInt32(&calls, 1); return "hello" })
			if got != "hello" {
				t.Errorf("got %q", got)
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("load ran %d times", calls)
	}
}

func TestSplitPassages(t *testing.T) {
	text := strings.Repeat("x", 2000)
	p := SplitPassages(text, 800, 100)
	if len(p) != 3 {
		t.Fatalf("got %d passages", len(p))
	}
	if !strings.HasPrefix(p[1], p[0][len(p[0])-100:]) {
		t.Errorf("overlap missing")
	}
	if got := SplitPassages("short", 800, 100); len(got) != 1 {
		t.Errorf("short: %d", len(got))
	}
	words := strings.Repeat("abcdefghi ", 200)
	for i, ps := range SplitPassages(words, 800, 100) {
		if i == 0 && !strings.HasSuffix(strings.TrimRight(ps, " "), "abcdefghi") {
			t.Errorf("word cut: %q", ps[len(ps)-12:])
		}
	}
}

func TestBM25Scores(t *testing.T) {
	s := BM25Scores("solid state battery", []string{"solid state battery cost", "weather report", "battery"})
	if !(s[0] > s[2] && s[2] > s[1] && s[1] == 0) {
		t.Errorf("scores = %v", s)
	}
}
