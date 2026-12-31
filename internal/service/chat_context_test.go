package service

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// memChunks is an in-memory ChunkRepository for the context stages.
type memChunks struct {
	repository.ChunkRepository
	chunks []*models.Chunk // in chunk_index order per document
}

func (m *memChunks) ListByIDs(_ context.Context, ids []string) ([]*models.Chunk, error) {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []*models.Chunk
	for _, c := range m.chunks {
		if want[c.ID] {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memChunks) ListByDocumentID(_ context.Context, doc string) ([]*models.Chunk, error) {
	var out []*models.Chunk
	for _, c := range m.chunks {
		if c.DocumentID == doc {
			out = append(out, c)
		}
	}
	return out, nil
}

// resumeChunks mirrors the reported resume: the current role sits at the end
// of chunk 0, past the 400-char preview saved with each answer.
func resumeChunks() []*models.Chunk {
	head := "# Candidate\n" + strings.Repeat("Summary of skills and background. ", 12) +
		"\n## PROFESSIONAL EXPERIENCE\nSoftware Engineer September 2022 - Present Northwind Cloud"
	texts := []string{
		head,
		"Northwind Cloud is an AWS cost optimization platform.",
		"Designed and maintained Go microservices.",
		"Software Engineer Intern March 2022 - Aug 2022 Tailspin Labs, Bangalore",
	}
	var out []*models.Chunk
	for i, t := range texts {
		out = append(out, &models.Chunk{
			ID: "c" + string(rune('0'+i)), DocumentID: "resume", KnowledgeBaseID: "kb1",
			Content: t, ChunkIndex: i,
		})
	}
	return out
}

// savedRefs builds an assistant message whose references hold clipped
// previews, as buildReferences saves them.
func savedRefs(t *testing.T, chunks ...*models.Chunk) *models.Message {
	t.Helper()
	type ref struct {
		Content    string  `json:"content"`
		DocumentID string  `json:"document_id"`
		ChunkID    string  `json:"chunk_id"`
		Score      float64 `json:"score"`
	}
	var refs []ref
	for _, c := range chunks {
		refs = append(refs, ref{Content: truncate(c.Content, 400), DocumentID: c.DocumentID, ChunkID: c.ID, Score: 0.44})
	}
	b, err := json.Marshal(refs)
	if err != nil {
		t.Fatal(err)
	}
	return &models.Message{Role: models.RoleAssistant, References: string(b)}
}

func TestAddHistoryReferences_ReloadsFullTextRanksBelowFreshAndCaps(t *testing.T) {
	chunks := resumeChunks()
	if !strings.Contains(chunks[0].Content, "Northwind Cloud") || strings.Contains(truncate(chunks[0].Content, 400), "Northwind Cloud") {
		t.Fatal("fixture must put Northwind Cloud past the 400-char preview")
	}
	svc := &ChatService{chunkRepo: &memChunks{chunks: chunks}}
	fresh := &vectorstore.SearchResult{ID: "c2", ChunkID: "c2", DocumentID: "resume", Content: chunks[2].Content, OriginalScore: 0.43, Score: 0.43, MatchType: "vector"}
	pCtx := &chatPipelineContext{
		request:       &ChatRequest{KnowledgeBaseIDs: []string{"kb1"}},
		rawMessages:   []*models.Message{savedRefs(t, chunks[3], chunks[0], chunks[2], chunks[1])},
		searchResults: []*vectorstore.SearchResult{fresh},
	}

	svc.addHistoryReferences(context.Background(), pCtx)

	if len(pCtx.searchResults) != 1+maxHistoryRefs {
		t.Fatalf("want fresh + %d history results, got %d", maxHistoryRefs, len(pCtx.searchResults))
	}
	seen := map[string]int{}
	for _, r := range pCtx.searchResults {
		seen[r.ChunkID]++
	}
	if seen["c2"] != 1 {
		t.Fatalf("chunk found fresh must not be added again: %v", seen)
	}
	for _, r := range pCtx.searchResults[1:] {
		if r.MatchType != "history" {
			t.Fatalf("carried-over result has match type %q", r.MatchType)
		}
		if r.OriginalScore >= fresh.OriginalScore {
			t.Fatalf("history score %.3f must rank below fresh %.3f", r.OriginalScore, fresh.OriginalScore)
		}
		if r.ChunkID == "c0" && !strings.Contains(r.Content, "Present Northwind Cloud") {
			t.Fatal("history chunk must carry its full text, not the saved preview")
		}
	}
	if pCtx.searchResults[1].ChunkID != "c3" || pCtx.searchResults[2].ChunkID != "c0" {
		t.Fatalf("history must keep the previous answer's order, got %s, %s", pCtx.searchResults[1].ChunkID, pCtx.searchResults[2].ChunkID)
	}
}

func TestAddHistoryReferences_SkipsChunksOutsideSelectedKBs(t *testing.T) {
	chunks := resumeChunks()
	svc := &ChatService{chunkRepo: &memChunks{chunks: chunks}}
	pCtx := &chatPipelineContext{
		request:     &ChatRequest{KnowledgeBaseIDs: []string{"other-kb"}},
		rawMessages: []*models.Message{savedRefs(t, chunks[0])},
	}
	svc.addHistoryReferences(context.Background(), pCtx)
	if len(pCtx.searchResults) != 0 {
		t.Fatalf("chunk from an unselected KB was carried over: %+v", pCtx.searchResults)
	}
}

func TestExpandSmallDocuments_SendsShortDocumentWholeOnce(t *testing.T) {
	chunks := resumeChunks()
	svc := &ChatService{chunkRepo: &memChunks{chunks: chunks}}
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{
		{ChunkID: "c3", DocumentID: "resume", Content: chunks[3].Content, Score: 0.6},
		{ChunkID: "x1", DocumentID: "other", Content: "unrelated", Score: 0.5},
		{ChunkID: "c2", DocumentID: "resume", Content: chunks[2].Content, Score: 0.7},
	}}

	svc.expandSmallDocuments(context.Background(), pCtx)

	if len(pCtx.rerankResults) != 2 {
		t.Fatalf("want whole resume + other doc, got %d results", len(pCtx.rerankResults))
	}
	whole := pCtx.rerankResults[0]
	if whole.DocumentID != "resume" || whole.MatchType != "document" {
		t.Fatalf("whole document must take its first fragment's place: %+v", whole)
	}
	for _, want := range []string{"Present Northwind Cloud", "AWS cost optimization", "Tailspin Labs"} {
		if !strings.Contains(whole.Content, want) {
			t.Fatalf("whole document is missing %q", want)
		}
	}
	if strings.Index(whole.Content, "Northwind Cloud") > strings.Index(whole.Content, "Tailspin Labs") {
		t.Fatal("whole document must keep chunk order")
	}
	if whole.Score != 0.7 {
		t.Fatalf("whole document keeps the best fragment score, got %.2f", whole.Score)
	}
}

func TestExpandSmallDocuments_LeavesLongDocumentsAlone(t *testing.T) {
	var chunks []*models.Chunk
	for i := 0; i < wholeDocMaxChunks+1; i++ {
		chunks = append(chunks, &models.Chunk{ID: "b" + string(rune('a'+i)), DocumentID: "book", Content: "page text", ChunkIndex: i})
	}
	big := &models.Chunk{ID: "big", DocumentID: "long", Content: strings.Repeat("x", wholeDocMaxChars+1)}
	svc := &ChatService{chunkRepo: &memChunks{chunks: append(chunks, big)}}
	in := []*vectorstore.SearchResult{
		{ChunkID: "ba", DocumentID: "book", Content: "page text"},
		{ChunkID: "big", DocumentID: "long", Content: "fragment"},
	}
	pCtx := &chatPipelineContext{rerankResults: append([]*vectorstore.SearchResult(nil), in...)}

	svc.expandSmallDocuments(context.Background(), pCtx)

	if len(pCtx.rerankResults) != 2 || pCtx.rerankResults[0].Content != "page text" || pCtx.rerankResults[1].Content != "fragment" {
		t.Fatalf("documents over the chunk or size limit must stay as fragments: %+v", pCtx.rerankResults)
	}
}

func TestWithTodayDate(t *testing.T) {
	got := withTodayDate("You are helpful.\n", time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC))
	if !strings.HasPrefix(got, "You are helpful.") || !strings.Contains(got, "Today's date is 19 December 2026.") || !strings.Contains(got, "\"Present\"") {
		t.Fatalf("unexpected prompt: %q", got)
	}
}

func TestLastAnswerChunkIDs_TheSourcesItCites(t *testing.T) {
	refs := `[{"chunk_id":"c1"},{"chunk_id":"c2"},{"chunk_id":"c3"},{"chunk_id":"c4"},{"chunk_id":"c2"}]`
	for content, want := range map[string]string{
		"Site X runs on slot-sync [1]. Team Heron owns it [4].": "c1,c4",
		"It is so [3][1], see [3].":                             "c3,c1",
		"All of them [2-4].":                                    "c2,c3,c4",
		"Both [2, 4].":                                          "c2,c4",
		"The same passage twice [2][5].":                        "c2",
		"No citations here.":                                    "c1,c2,c3,c4",
		"Only code: `a[2]`, and a number too high [9].":         "c1,c2,c3,c4",
		"A link [2](https://example.com).":                      "c1,c2,c3,c4",
		"Fine [3].\n:::followups\n- What about [1]?":            "c3",
	} {
		msgs := []*models.Message{
			{Role: models.RoleAssistant, Content: "Older [1].", References: `[{"chunk_id":"old"}]`},
			{Role: models.RoleAssistant, Content: content, References: refs},
			{Role: models.RoleUser, Content: "and now?"},
		}
		if got := strings.Join(lastAnswerChunkIDs(msgs), ","); got != want {
			t.Errorf("%q: %s, want %s", content, got, want)
		}
	}
}

// A follow-up gets the passages the last answer used, also when the search
// alone would fill the context.
func TestLookup_CarriedSourcesKeepTheirPlace(t *testing.T) {
	fresh, old := longChunks("new"), longChunks("old")
	repo := &partsRepo{corpus: corpus{windowRepo: windowRepo{chunks: slices.Concat(fresh, old)}}, hits: map[string][]string{"q": chunkIDs(fresh)}}
	for _, c := range repo.chunks {
		c.KnowledgeBaseID = "kb"
	}
	size := len(fresh[0].Content)
	for name, c := range map[string]struct{ topK, budget int }{
		"passages": {6, 0},
		"budget":   {16, 6*size + size/2},
	} {
		t.Run(name, func(t *testing.T) {
			search := searchOver(t, &fakeIndex{}, repo, http.StatusOK)
			search.config.Conversation.RerankTopK, search.config.Conversation.ContextBudgetChars = c.topK, c.budget
			svc := &ChatService{searchSvc: search, chunkRepo: repo, config: search.config}
			pCtx := &chatPipelineContext{
				eventBus: event.NewEventBus(), rewrittenQuery: "q",
				request: &ChatRequest{Query: "q", KnowledgeBaseIDs: []string{"kb"}},
				plan:    &QueryPlan{Op: PlanLookup},
				rawMessages: []*models.Message{{Role: models.RoleAssistant, Content: "It is [2], by them [3].",
					References: `[{"chunk_id":"old-0"},{"chunk_id":"old-1"},{"chunk_id":"old-2"}]`}},
			}
			if err := svc.runLookup(context.Background(), pCtx); err != nil {
				t.Fatal(err)
			}
			if got := ids(pCtx.rerankResults); len(got) != 6 || got[0] != "new-0" || !slices.Equal(got[4:], []string{"old-1", "old-2"}) {
				t.Fatalf("context = %v, want 4 new passages, then the two the last answer cited", got)
			}
		})
	}
}
