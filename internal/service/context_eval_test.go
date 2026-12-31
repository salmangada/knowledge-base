package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// fakeIndex is a vector index that returns hits (chunk IDs, best first) or err.
type fakeIndex struct {
	hits []string
	err  error
}

func (f *fakeIndex) Search(_ context.Context, _ int, _ []float32, topK int, _ float64, kbID string, _ ...string) ([]*vectorstore.SearchResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []*vectorstore.SearchResult
	for i, id := range f.hits {
		if i == topK {
			break
		}
		doc, _, _ := strings.Cut(id, "-")
		out = append(out, &vectorstore.SearchResult{ID: id, ChunkID: id, DocumentID: doc, KnowledgeBaseID: kbID, Score: 1 - float64(i)/100})
	}
	return out, nil
}

// corpus is an in-memory chunk store; keyword search finds nothing, or fails
// with keywordErr.
type corpus struct {
	windowRepo
	keywordErr error
	named      []string // chunks the name search finds, best first
}

func (c *corpus) ListSearchableByIDs(_ context.Context, ids []string) ([]*models.Chunk, error) {
	var out []*models.Chunk
	for _, ch := range c.chunks {
		if containsString(ids, ch.ID) {
			out = append(out, ch)
		}
	}
	return out, nil
}

func (c *corpus) ListByIDs(ctx context.Context, ids []string) ([]*models.Chunk, error) {
	return c.ListSearchableByIDs(ctx, ids)
}

func (c *corpus) ListByDocumentID(_ context.Context, doc string) ([]*models.Chunk, error) {
	var out []*models.Chunk
	for _, ch := range c.chunks {
		if ch.DocumentID == doc {
			out = append(out, ch)
		}
	}
	return out, nil
}

func (c *corpus) FullTextSearch(context.Context, string, []string, []string, int) ([]repository.FullTextResult, error) {
	return nil, c.keywordErr
}

func (c *corpus) NameSearch(_ context.Context, _ string, _, _ []string, _ int) ([]repository.FullTextResult, error) {
	var out []repository.FullTextResult
	for _, id := range c.named {
		for _, ch := range c.chunks {
			if ch.ID == id {
				out = append(out, repository.FullTextResult{Chunk: *ch, Rank: 1 - float64(len(out))/100})
			}
		}
	}
	return out, c.keywordErr
}

func (c *corpus) FuzzySearch(context.Context, string, []string, []string, int) ([]string, []repository.FullTextResult, error) {
	return nil, nil, c.keywordErr
}

// searchOver builds a search service over index and repo whose embedding
// provider answers with embedStatus.
func searchOver(t *testing.T, index vectorIndex, repo repository.ChunkRepository, embedStatus int) *SearchService {
	t.Helper()
	var hits int32
	srv := openAIFake(t, &hits, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(embedStatus)
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"index": 0, "embedding": []float32{1, 2, 3}}}})
	})
	cfg := &config.Config{}
	cfg.Conversation.EmbeddingTopK = 20
	cfg.Conversation.RerankTopK = 16
	return &SearchService{embedding: newOpenAIEmbedder(srv.URL, false), qdrant: index, chunkRepo: repo, config: cfg}
}

func TestScoreContext(t *testing.T) {
	// Long chunks, and more of them than are sent whole, so the context is
	// exactly the hits.
	var chunks []*models.Chunk
	for i, c := range docChunks("a", 14) {
		c.Content = strings.Repeat(string(rune('a'+i))+"filler ", 60) + " fact" + string(rune('a'+i))
		chunks = append(chunks, c)
	}
	repo := &corpus{windowRepo: windowRepo{chunks: chunks}}
	search := searchOver(t, &fakeIndex{hits: []string{"a-3", "a-7"}}, repo, http.StatusOK)
	svc := &ChatService{searchSvc: search, chunkRepo: repo, config: search.config}
	data := evaldata.Dataset{DefaultKBIDs: []string{"kb"}, Queries: []evaldata.EvalQuery{
		{Query: "in context", Evidence: []string{"factd"}}, // chunk 3
		{Query: "not found", Evidence: []string{"factz"}},
	}}
	report := &EvalReport{Results: []EvalQueryResult{{Query: "in context"}, {Query: "not found"}}}

	if err := svc.ScoreContext(context.Background(), data, nil, report); err != nil {
		t.Fatal(err)
	}

	if err := svc.ScoreDepth(context.Background(), data, nil, report); err != nil {
		t.Fatal(err)
	}

	m := report.Context
	if m == nil || m.Evaluated != 2 || m.Hits != 1 || m.HitAt20 != 1 || m.HitAt50 != 1 {
		t.Fatalf("metrics = %+v, want 1 of 2 hits at every depth", m)
	}
	if want := len(chunks[3].Content) + len(chunks[7].Content); m.AvgChars != want {
		t.Errorf("average context = %d chars, want %d", m.AvgChars, want)
	}
	if !report.Results[0].ContextHit || report.Results[1].ContextHit {
		t.Errorf("per-question hits = %+v", report.Results)
	}
}

func TestScoreContext_TwoPartQuestionsNeedBothHalves(t *testing.T) {
	limits, price, shared := longChunks("limits"), longChunks("price"), longChunks("shared")
	limits[0].Content += " limitfact"
	price[0].Content += " pricefact"
	repo := &partsRepo{corpus: corpus{windowRepo: windowRepo{chunks: slices.Concat(limits, price, shared)}}}
	repo.hits = map[string][]string{
		"limits and price?": append(chunkIDs(shared), "limits-0"), // one search misses the price
		"limits":            {"limits-0"},
		"price":             {"price-0"},
		"nothing":           {"shared-0"},
	}
	search := searchOver(t, &fakeIndex{}, repo, http.StatusOK)
	svc := &ChatService{searchSvc: search, chunkRepo: repo, config: search.config}
	part := func(search, evidence string) evaldata.QuestionPart {
		return evaldata.QuestionPart{Search: search, Evidence: []string{evidence}}
	}
	data := evaldata.Dataset{DefaultKBIDs: []string{"kb"}, TwoPart: []evaldata.TwoPartQuery{
		{Query: "limits and price?", Parts: []evaldata.QuestionPart{part("limits", "limitfact"), part("price", "pricefact")}},
		{Query: "limits and price?", Parts: []evaldata.QuestionPart{part("limits", "limitfact"), part("nothing", "pricefact")}},
	}}
	report := &EvalReport{}
	if err := svc.ScoreContext(context.Background(), data, nil, report); err != nil {
		t.Fatal(err)
	}
	if m := report.Context; m.TwoPart != 2 || m.TwoPartHits != 1 || m.TwoPartOneSearch != 0 {
		t.Fatalf("metrics = %+v, want both halves for 1 of 2, and for none with one search", m)
	}
	if !slices.Equal(report.Context.TwoPartMissed, []string{"limits and price?"}) {
		t.Errorf("missed = %v", report.Context.TwoPartMissed)
	}
}

func TestScoreContext_NeedsEveryFactAndSkipsQuestionsWithout(t *testing.T) {
	x, y, shared := longChunks("x"), longChunks("y"), longChunks("shared")
	x[0].Content += " x uses y"
	y[0].Content += " Team B owns y"
	repo := &partsRepo{corpus: corpus{windowRepo: windowRepo{chunks: slices.Concat(x, y, shared)}}, failed: map[string]bool{"down": true}}
	repo.hits = map[string][]string{"both": {"x-0", "y-0"}, "half": {"x-0"}, "phone?": {"shared-0"}}
	search := searchOver(t, &fakeIndex{}, repo, http.StatusOK)
	svc := &ChatService{searchSvc: search, chunkRepo: repo, config: search.config}
	facts := []evaldata.StringList{{"x uses y"}, {"y: Team B", "Team B owns y"}}
	data := evaldata.Dataset{Queries: []evaldata.EvalQuery{
		{Query: "both", QuestionType: "multi_hop", Facts: facts},
		{Query: "half", QuestionType: "multi_hop", Facts: facts},
		{Query: "phone?", QuestionType: "unanswerable"},
		{Query: "down", QuestionType: "multi_hop", Facts: facts},
	}}
	report := &EvalReport{}
	for _, q := range data.Queries {
		report.Results = append(report.Results, EvalQueryResult{Query: q.Query, Type: q.QuestionType, Unscored: q.NoAnswer()})
	}

	// "down" fails: its error is returned, and the others are still scored.
	if err := svc.ScoreContext(context.Background(), data, []string{"kb"}, report); !errors.Is(err, ErrSearchUnavailable) {
		t.Fatalf("err = %v, want the failed search", err)
	}

	m := report.Context
	if m == nil || m.Evaluated != 2 || m.Hits != 1 || m.Recall != 0.75 {
		t.Fatalf("context = %+v, want 1 of 2 complete and 3 of 4 facts", m)
	}
	if !report.Results[0].ContextHit || report.Results[1].ContextHit {
		t.Errorf("hits = %+v", report.Results)
	}
	if len(report.ByType) == 0 || report.ByType[0].ContextHits != 1 {
		t.Errorf("by type = %+v, want the context hits counted", report.ByType)
	}
}

func TestScoreContext_SearchFailureIsAnError(t *testing.T) {
	repo := &corpus{}
	search := searchOver(t, &fakeIndex{err: errors.New("down")}, repo, http.StatusUnauthorized)
	svc := &ChatService{searchSvc: search, chunkRepo: repo, config: search.config}
	data := evaldata.Dataset{DefaultKBIDs: []string{"kb"}, Queries: []evaldata.EvalQuery{{Query: "q", Evidence: []string{"x"}}}}

	if err := svc.ScoreContext(context.Background(), data, nil, &EvalReport{Results: make([]EvalQueryResult, 1)}); err == nil {
		t.Fatal("a failed search must not be scored as a miss")
	}
}

func TestRepeatedShare(t *testing.T) {
	r := func(s string) *vectorstore.SearchResult { return &vectorstore.SearchResult{Content: s} }
	words := "one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen"
	if got := repeatedShare([]*vectorstore.SearchResult{r(words), r("something else entirely that shares no run of words with the first one")}); got != 0 {
		t.Errorf("distinct passages: %v, want 0", got)
	}
	if got := repeatedShare([]*vectorstore.SearchResult{r(words), r(words)}); got != 0.5 {
		t.Errorf("the same passage twice: %v, want 0.5", got)
	}
}
