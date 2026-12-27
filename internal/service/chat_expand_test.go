package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// windowRepo is an in-memory ChunkRepository that answers ListWindows the way
// the SQL does and counts the calls. Any other method panics (nil embedded
// interface), which proves the expansion no longer walks chunks one by one.
type windowRepo struct {
	repository.ChunkRepository
	chunks []*models.Chunk
	err    error
	calls  int
	gotIDs []string
}

func (w *windowRepo) ListWindows(_ context.Context, ids []string, radius int) ([]*models.Chunk, error) {
	w.calls++
	w.gotIDs = append([]string(nil), ids...)
	if w.err != nil {
		return nil, w.err
	}
	type pos struct {
		doc string
		idx int
	}
	want := map[pos]bool{}
	for _, id := range ids {
		for _, h := range w.chunks {
			if h.ID == id {
				for i := h.ChunkIndex - radius; i <= h.ChunkIndex+radius; i++ {
					want[pos{h.DocumentID, i}] = true
				}
			}
		}
	}
	var out []*models.Chunk
	for _, c := range w.chunks {
		if want[pos{c.DocumentID, c.ChunkIndex}] {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DocumentID != out[j].DocumentID {
			return out[i].DocumentID < out[j].DocumentID
		}
		return out[i].ChunkIndex < out[j].ChunkIndex
	})
	return out, nil
}

// docChunks makes n short chunks "<doc>-w0" … in one document.
func docChunks(doc string, n int) []*models.Chunk {
	var out []*models.Chunk
	for i := 0; i < n; i++ {
		out = append(out, &models.Chunk{
			ID: fmt.Sprintf("%s-%d", doc, i), DocumentID: doc, ChunkIndex: i,
			Content: fmt.Sprintf("%s-w%d", doc, i),
		})
	}
	return out
}

func hitFor(c *models.Chunk) *vectorstore.SearchResult {
	return &vectorstore.SearchResult{ID: c.ID, ChunkID: c.ID, DocumentID: c.DocumentID, ChunkIndex: c.ChunkIndex, Content: c.Content}
}

func TestMergeAndExpand_LoadsAllWindowsInOneQuery(t *testing.T) {
	a, b := docChunks("a", 7), docChunks("b", 3)
	repo := &windowRepo{chunks: append(a, b...)}
	svc := &ChatService{chunkRepo: repo}

	long := &vectorstore.SearchResult{ID: "x", ChunkID: "x", DocumentID: "c", Content: strings.Repeat("long ", 100)}
	longText := long.Content
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{hitFor(a[3]), long, hitFor(b[0])}}

	svc.mergeAndExpandChunks(context.Background(), pCtx)

	if repo.calls != 1 {
		t.Fatalf("ListWindows called %d times, want 1 for all short hits", repo.calls)
	}
	if strings.Join(repo.gotIDs, ",") != "a-3,b-0" {
		t.Fatalf("asked for windows of %v, want only the short hits a-3,b-0", repo.gotIDs)
	}
	got := pCtx.rerankResults
	if want := "a-w1\na-w2\na-w3\na-w4\na-w5"; got[0].Content != want {
		t.Errorf("middle hit = %q, want the 2 chunks on each side and no more: %q", got[0].Content, want)
	}
	if got[1].Content != longText {
		t.Error("a chunk already long enough must not change")
	}
	if want := "b-w0\nb-w1\nb-w2"; got[2].Content != want {
		t.Errorf("first chunk of a document = %q, want %q (window stops at the start)", got[2].Content, want)
	}
}

func TestMergeAndExpand_CapsMergedLength(t *testing.T) {
	var chunks []*models.Chunk
	for i := 0; i < 5; i++ {
		chunks = append(chunks, &models.Chunk{
			ID: fmt.Sprintf("d-%d", i), DocumentID: "d", ChunkIndex: i,
			Content: fmt.Sprintf("%d%s", i, strings.Repeat("z", 299)),
		})
	}
	svc := &ChatService{chunkRepo: &windowRepo{chunks: chunks}}
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{hitFor(chunks[2])}}

	svc.mergeAndExpandChunks(context.Background(), pCtx)

	if n := len(pCtx.rerankResults[0].Content); n != 850 {
		t.Fatalf("merged length = %d, want the 850-char cap", n)
	}
	if !strings.HasPrefix(pCtx.rerankResults[0].Content, "0") {
		t.Fatal("merged text must start at the earliest neighbour")
	}
}

func TestMergeAndExpand_QueryErrorKeepsResults(t *testing.T) {
	a := docChunks("a", 3)
	repo := &windowRepo{chunks: a, err: errors.New("db down")}
	svc := &ChatService{chunkRepo: repo}
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{hitFor(a[1])}}

	svc.mergeAndExpandChunks(context.Background(), pCtx)

	if pCtx.rerankResults[0].Content != "a-w1" {
		t.Fatalf("content changed to %q after a failed lookup", pCtx.rerankResults[0].Content)
	}
}

func TestMergeAndExpand_NoShortHitsNoQuery(t *testing.T) {
	repo := &windowRepo{}
	svc := &ChatService{chunkRepo: repo}
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{
		{ChunkID: "x", DocumentID: "d", Content: strings.Repeat("long ", 100)},
	}}

	svc.mergeAndExpandChunks(context.Background(), pCtx)

	if repo.calls != 0 {
		t.Fatalf("ListWindows called %d times with no short hits", repo.calls)
	}
}

func TestWithinBudget(t *testing.T) {
	r := func(n int) *vectorstore.SearchResult {
		return &vectorstore.SearchResult{Content: strings.Repeat("x", n)}
	}
	in := []*vectorstore.SearchResult{r(5000), r(5000), r(3000), r(100)}
	if got := withinBudget(in, 12000); len(got) != 2 {
		t.Errorf("kept %d results, want the 2 that fit 12000 chars", len(got))
	}
	if got := withinBudget([]*vectorstore.SearchResult{r(20000), r(10)}, 12000); len(got) != 1 {
		t.Errorf("kept %d; the best result is always kept, alone when it is over budget", len(got))
	}
	if got := withinBudget(in, 0); len(got) != 4 {
		t.Errorf("budget 0 must keep all, kept %d", len(got))
	}
}

func TestAnswerTemperature(t *testing.T) {
	svc := &ChatService{config: &config.Config{}}
	if got := svc.answerTemperature(); got != defaultAnswerTemperature {
		t.Errorf("unset temperature = %v, want default %v", got, defaultAnswerTemperature)
	}
	svc.config.Conversation.AnswerTemperature = 0.5
	if got := svc.answerTemperature(); got != 0.5 {
		t.Errorf("configured temperature = %v, want 0.5", got)
	}
}
