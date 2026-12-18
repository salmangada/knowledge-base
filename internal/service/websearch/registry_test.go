package websearch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeProvider struct{ id string }

func (f fakeProvider) ID() string   { return f.id }
func (f fakeProvider) Name() string { return f.id }
func (f fakeProvider) Search(ctx context.Context, q string, o Options) ([]Result, error) {
	return nil, nil
}

func TestRegistry_GetFallsBackToDefaultThenFirst(t *testing.T) {
	r := NewRegistryFrom("searxng", fakeProvider{"brave"}, fakeProvider{"searxng"})
	if got := r.Get("brave").ID(); got != "brave" {
		t.Errorf("Get(brave) = %s", got)
	}
	if got := r.Get("").ID(); got != "searxng" {
		t.Errorf("Get(\"\") = %s", got)
	}
	if got := r.Get("nope").ID(); got != "searxng" {
		t.Errorf("Get(nope) = %s", got)
	}
	if r.Empty() {
		t.Error("registry should not be empty")
	}

	empty := NewRegistryFrom("")
	if empty.Get("") != nil {
		t.Error("empty registry Get should be nil")
	}
	if !empty.Empty() {
		t.Error("empty registry should be Empty")
	}
}

func TestBrave_Search(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/res/v1/web/search" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("X-Subscription-Token") != "k" {
			t.Errorf("token header = %q", r.Header.Get("X-Subscription-Token"))
		}
		q := r.URL.Query()
		if q.Get("q") != "go" || q.Get("count") != "3" || q.Get("extra_snippets") != "1" {
			t.Errorf("query = %v", q)
		}
		io.WriteString(w, `{"web":{"results":[{"title":"T","url":"https://a","description":"D","extra_snippets":["E1","E2"]}]}}`)
	}))
	defer srv.Close()

	got, err := NewBrave("k", srv.URL).Search(context.Background(), "go", Options{MaxResults: 3})
	if err != nil {
		t.Fatal(err)
	}
	want := Result{Title: "T", URL: "https://a", Content: "D\nE1\nE2"}
	if len(got) != 1 || got[0] != want {
		t.Errorf("got %+v", got)
	}
}

func TestBrave_CountCappedAt20(t *testing.T) {
	var count string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count = r.URL.Query().Get("count")
		io.WriteString(w, `{"web":{"results":[]}}`)
	}))
	defer srv.Close()

	if _, err := NewBrave("k", srv.URL).Search(context.Background(), "go", Options{MaxResults: 50}); err != nil {
		t.Fatal(err)
	}
	if count != "20" {
		t.Errorf("count = %s", count)
	}
}

func TestSearXNG_Search(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Errorf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("format") != "json" || q.Get("q") != "go" {
			t.Errorf("query = %v", q)
		}
		io.WriteString(w, `{"results":[{"title":"T","url":"https://a","content":"C"},{"title":"T2","url":"https://b","content":"C2"}]}`)
	}))
	defer srv.Close()

	got, err := NewSearXNG(srv.URL).Search(context.Background(), "go", Options{MaxResults: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "T" || got[0].Content != "C" {
		t.Errorf("got %+v", got)
	}
}

func TestTavily_IncludeRawContent(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		json.NewDecoder(r.Body).Decode(&body)
		io.WriteString(w, `{"results":[{"title":"T","url":"https://a","content":"C","raw_content":"FULL"}]}`)
	}))
	defer srv.Close()
	tv := NewTavily("k", srv.URL)

	got, err := tv.Search(context.Background(), "go", Options{MaxResults: 2, IncludeRawContent: true})
	if err != nil {
		t.Fatal(err)
	}
	if body["include_raw_content"] != true || body["search_depth"] != "advanced" {
		t.Errorf("body = %v", body)
	}
	if len(got) != 1 || got[0].RawContent != "FULL" {
		t.Errorf("got %+v", got)
	}

	if _, err := tv.Search(context.Background(), "go", Options{MaxResults: 2}); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["include_raw_content"]; ok {
		t.Errorf("include_raw_content should be omitted: %v", body)
	}
	if _, ok := body["search_depth"]; ok {
		t.Errorf("search_depth should be omitted: %v", body)
	}
}

func TestProvider_Non200IsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	_, err := NewBrave("k", srv.URL).Search(context.Background(), "go", Options{MaxResults: 3})
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("err = %v", err)
	}
}

func TestProviders_TransportErrorHidesSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	base := srv.URL
	srv.Close() // every call now fails at the transport layer
	const key = "sekret-key-123"
	providers := []Provider{
		NewSerpAPI(key, base),
		NewTavily(key, base),
		NewBrave(key, base),
		NewSearXNG(base + "/" + key),
	}
	for _, p := range providers {
		_, err := p.Search(context.Background(), "go", Options{MaxResults: 3})
		if err == nil {
			t.Fatalf("%s: expected an error", p.ID())
		}
		if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), base) {
			t.Errorf("%s: error leaks the request URL: %v", p.ID(), err)
		}
	}
}

func TestForUser_OnlyKeyedEngines(t *testing.T) {
	r := ForUser(map[string]string{"brave": "k", "tavily": "  "}, "http://sx")
	l := r.List()
	if len(l) != 2 || l[0].ID != "brave" || l[1].ID != "searxng" {
		t.Fatalf("list %+v", l)
	}
	if r.Get("").ID() != "brave" || r.Get("tavily").ID() != "brave" {
		t.Error("fallback should be brave")
	}
}

func TestCatalog_AllFourWithReasons(t *testing.T) {
	c := Catalog(nil, "")
	if len(c) != 4 {
		t.Fatalf("len %d", len(c))
	}
	want := []string{"tavily", "serpapi", "brave", "searxng"}
	for i, a := range c {
		if a.ID != want[i] || a.Available {
			t.Fatalf("entry %d %+v", i, a)
		}
		if r := map[bool]string{true: "not_configured", false: "no_key"}[i == 3]; a.Reason != r {
			t.Errorf("reason %q", a.Reason)
		}
	}
}

func TestRegistryFrom_EmptyWhenAbsent(t *testing.T) {
	r := RegistryFrom(context.Background())
	if r == nil || !r.Empty() {
		t.Fatal("want empty non-nil")
	}
	r2 := NewRegistryFrom("", fakeProvider{"x"})
	if RegistryFrom(WithRegistry(context.Background(), r2)) != r2 {
		t.Fatal("not round-tripped")
	}
}

func TestProviders_StatusErrorOmitsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte("sk-secret-xyz"))
	}))
	defer srv.Close()
	for _, p := range []Provider{NewTavily("k", srv.URL), NewSerpAPI("k", srv.URL), NewBrave("k", srv.URL), NewSearXNG(srv.URL)} {
		_, err := p.Search(context.Background(), "q", Options{MaxResults: 1})
		var se *StatusError
		if !errors.As(err, &se) || se.Status != 422 || strings.Contains(err.Error(), "sk-secret-xyz") {
			t.Errorf("%s: err = %v", p.ID(), err)
		}
	}
}
