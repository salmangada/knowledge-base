package deepresearch

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

type fakeHybrid struct{ res []*vectorstore.SearchResult }

func (f fakeHybrid) HybridSearch(context.Context, string, []string, int) ([]*vectorstore.SearchResult, error) {
	return f.res, nil
}

type countDocs struct {
	repository.DocumentRepository
	calls int
}

func (c *countDocs) GetByID(_ context.Context, id string) (*models.Document, error) {
	c.calls++
	return &models.Document{ID: id, FileName: "file.pdf"}, nil
}

type fakeKBs struct {
	repository.KnowledgeBaseRepository
}

func (fakeKBs) GetByID(_ context.Context, id string) (*models.KnowledgeBase, error) {
	return &models.KnowledgeBase{ID: id, Name: "My KB"}, nil
}

func TestKBSearcher_ResolvesTitlesOnce(t *testing.T) {
	res := []*vectorstore.SearchResult{
		{ChunkID: "c1", DocumentID: "d1", KnowledgeBaseID: "k1", Content: "a", Score: 1},
		{ChunkID: "c2", DocumentID: "d1", KnowledgeBaseID: "k1", Content: "b", Score: 2},
		{ChunkID: "c3", DocumentID: "d1", KnowledgeBaseID: "k1", Content: "c", Score: 3},
	}
	docs := &countDocs{}
	s := NewKBSearcher(fakeHybrid{res}, docs, fakeKBs{})
	hits, err := s.Search(context.Background(), "q", []string{"k1"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 3 || docs.calls != 1 {
		t.Fatalf("hits=%d calls=%d", len(hits), docs.calls)
	}
	for _, h := range hits {
		if h.DocumentTitle != "file.pdf" || h.KBName != "My KB" || h.KBID != "k1" {
			t.Fatalf("bad hit %+v", h)
		}
	}
}

type fakeCE struct {
	s   []float64
	err error
}

func (f fakeCE) Rerank(context.Context, string, []string) ([]float64, error) { return f.s, f.err }

func TestRanker_UsesCrossEncoder(t *testing.T) {
	got := NewRanker(fakeCE{s: []float64{0.1, 0.9}}).Score(context.Background(), "q", []string{"a", "b"})
	if !reflect.DeepEqual(got, []float64{0.1, 0.9}) {
		t.Fatalf("got %v", got)
	}
}

func TestRanker_FallsBackToBM25(t *testing.T) {
	p := []string{"go testing tips", "cooking pasta"}
	want := BM25Scores("go testing", p)
	for name, r := range map[string]Ranker{
		"error": NewRanker(fakeCE{err: errors.New("boom")}),
		"nil":   NewRanker(nil),
		"len":   NewRanker(fakeCE{s: []float64{1}}),
	} {
		if got := r.Score(context.Background(), "go testing", p); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v want %v", name, got, want)
		}
	}
}

type ctxHybrid struct{ expansion *bool }

func (f ctxHybrid) HybridSearch(ctx context.Context, _ string, _ []string, _ int) ([]*vectorstore.SearchResult, error) {
	*f.expansion = service.QueryExpansionAllowed(ctx)
	return nil, nil
}

// Deep research runs many searches; it must not add the low-recall query
// expansion (extra embedding calls per search) on top.
func TestKBSearcher_DisablesQueryExpansion(t *testing.T) {
	allowed := true
	k := NewKBSearcher(ctxHybrid{expansion: &allowed}, &countDocs{}, fakeKBs{})
	if _, err := k.Search(context.Background(), "q", []string{"k1"}, 5); err != nil {
		t.Fatal(err)
	}
	if allowed {
		t.Fatal("deep research KB search must disable query expansion")
	}
	if !service.QueryExpansionAllowed(context.Background()) {
		t.Fatal("expansion stays on by default")
	}
}
