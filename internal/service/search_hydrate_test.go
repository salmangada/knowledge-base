package service

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// searchableChunks serves ListSearchableByIDs from a map; any ID missing from
// it stands for a chunk that is gone or whose document is not ready.
type searchableChunks struct {
	repository.ChunkRepository
	chunks map[string]*models.Chunk
	err    error
	calls  int
	asked  []string
}

func (r *searchableChunks) ListSearchableByIDs(_ context.Context, ids []string) ([]*models.Chunk, error) {
	r.calls++
	r.asked = append(r.asked, ids...)
	if r.err != nil {
		return nil, r.err
	}
	var out []*models.Chunk
	for _, id := range ids {
		if c, ok := r.chunks[id]; ok {
			out = append(out, c)
		}
	}
	return out, nil
}

func ids(results []*vectorstore.SearchResult) []string {
	out := make([]string, len(results))
	for i, r := range results {
		out[i] = r.ChunkID
		if out[i] == "" {
			out[i] = "graph:" + r.Content
		}
	}
	return out
}

func TestHydrateResultsFillsVectorHitsInOneQuery(t *testing.T) {
	repo := &searchableChunks{chunks: map[string]*models.Chunk{
		"a": {ID: "a", Content: "alpha text", Metadata: `{"page":1}`},
		"c": {ID: "c", Content: "gamma text", Metadata: `{}`},
	}}
	s := &SearchService{chunkRepo: repo}

	results := []*vectorstore.SearchResult{
		{ChunkID: "a", MatchType: "vector"},
		{ChunkID: "k", Content: "keyword text", MatchType: "keyword"},
		{ChunkID: "b", MatchType: "vector"}, // gone or not ready
		{Content: "Entity: Kafka", MatchType: "graph"},
		{ChunkID: "c", MatchType: "vector"},
	}

	got, _ := s.hydrateResults(context.Background(), results)

	want := []string{"a", "k", "graph:Entity: Kafka", "c"}
	if g := ids(got); len(g) != len(want) {
		t.Fatalf("results = %v, want %v", g, want)
	} else {
		for i := range want {
			if g[i] != want[i] {
				t.Fatalf("results = %v, want %v (order must be kept)", g, want)
			}
		}
	}
	if got[0].Content != "alpha text" || got[0].Metadata != `{"page":1}` {
		t.Errorf("vector hit a = %q / %q, want its text and metadata from Postgres", got[0].Content, got[0].Metadata)
	}
	if got[1].Content != "keyword text" {
		t.Errorf("keyword hit text changed to %q", got[1].Content)
	}
	if repo.calls != 1 {
		t.Errorf("ListSearchableByIDs called %d times, want 1", repo.calls)
	}
	if len(repo.asked) != 3 {
		t.Errorf("asked for %v, want only the three vector hits", repo.asked)
	}
}

func TestHydrateResultsDropsVectorHitsWhenLookupFails(t *testing.T) {
	s := &SearchService{chunkRepo: &searchableChunks{err: errors.New("db down")}}
	results := []*vectorstore.SearchResult{
		{ChunkID: "a", MatchType: "vector"},
		{ChunkID: "k", Content: "keyword text", MatchType: "keyword"},
	}

	got, _ := s.hydrateResults(context.Background(), results)

	if g := ids(got); len(g) != 1 || g[0] != "k" {
		t.Fatalf("results = %v, want only the keyword hit (never a hit without text)", g)
	}
}

func TestHydrateResultsSkipsQueryWithoutVectorHits(t *testing.T) {
	repo := &searchableChunks{}
	s := &SearchService{chunkRepo: repo}
	results := []*vectorstore.SearchResult{{ChunkID: "k", Content: "keyword text"}}

	got, _ := s.hydrateResults(context.Background(), results)

	if len(got) != 1 || repo.calls != 0 {
		t.Fatalf("got %d results and %d queries, want 1 result and no query", len(got), repo.calls)
	}
}

func TestFuseRRF_TiesKeepSourceOrder(t *testing.T) {
	list := func(ids ...string) (out []*vectorstore.SearchResult) {
		for i, id := range ids {
			out = append(out, &vectorstore.SearchResult{ChunkID: id, Score: 1 - float64(i)/10})
		}
		return out
	}
	for i := 0; i < 50; i++ {
		var got []string
		for _, r := range fuseRRF(list("v1", "v2", "v3"), list("k1", "k2", "k3")) {
			got = append(got, r.ChunkID)
		}
		if strings.Join(got, " ") != "v1 k1 v2 k2 v3 k3" {
			t.Fatalf("run %d: order = %v; equal ranks must keep the source order", i, got)
		}
	}
}

func TestHybridSearch_PutsTheNamedThingBeforeItsLookalikes(t *testing.T) {
	repo := &corpus{windowRepo: windowRepo{chunks: docChunks("a", 6)}, named: []string{"a-5", "a-2"}}
	// Vector search likes the lookalikes a-0 and a-1 best, and a-5 not at all.
	search := searchOver(t, &fakeIndex{hits: []string{"a-0", "a-1", "a-2", "a-3"}}, repo, http.StatusOK)
	got, err := search.HybridSearch(context.Background(), "port of tracking-api", []string{"kb"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range got {
		ids = append(ids, r.ChunkID)
	}
	if want := []string{"a-2", "a-0", "a-5"}; len(ids) < 3 || !slices.Equal(ids[:3], want) {
		t.Fatalf("order = %v, want it to start %v (in both lists first, then by rank)", ids, want)
	}
}
