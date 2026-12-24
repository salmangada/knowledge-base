package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// memSummaries is an in-memory SummaryRepository.
type memSummaries struct {
	mu        sync.Mutex
	sections  map[string]map[int]*models.DocumentSection
	summaries map[string]string
	saveErr   error // returned by SaveDocumentSummary
}

func newMemSummaries() *memSummaries {
	return &memSummaries{sections: map[string]map[int]*models.DocumentSection{}, summaries: map[string]string{}}
}

func (m *memSummaries) ListSections(_ context.Context, docID string) ([]*models.DocumentSection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*models.DocumentSection
	for _, s := range m.sections[docID] {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}

func (m *memSummaries) SaveSection(_ context.Context, sec *models.DocumentSection) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sections[sec.DocumentID] == nil {
		m.sections[sec.DocumentID] = map[int]*models.DocumentSection{}
	}
	if _, ok := m.sections[sec.DocumentID][sec.Seq]; !ok {
		m.sections[sec.DocumentID][sec.Seq] = sec
	}
	return nil
}

func (m *memSummaries) SaveDocumentSummary(_ context.Context, docID, _, summary string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveErr != nil {
		return m.saveErr
	}
	m.summaries[docID] = summary
	return nil
}

func (m *memSummaries) CopyFrom(context.Context, string, string, string) (bool, error) {
	return false, nil
}

func (m *memSummaries) DeleteByDocumentID(_ context.Context, docID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sections, docID)
	delete(m.summaries, docID)
	return nil
}

// summaryLLM answers section prompts with a bullet naming the part, fails
// the parts listed in fail, and answers the document prompt with a fixed
// summary. It records every prompt.
type summaryLLM struct {
	mu      sync.Mutex
	prompts []string
	fail    map[string]bool // "part N of" substrings to fail
}

func (f *summaryLLM) Chat(_ context.Context, msgs []llm.Message, _ llm.Options) (string, error) {
	p := msgs[len(msgs)-1].Content
	f.mu.Lock()
	f.prompts = append(f.prompts, p)
	f.mu.Unlock()
	if strings.HasPrefix(p, "You are summarizing one part") {
		for marker := range f.fail {
			if strings.Contains(p, marker) {
				return "", errors.New("model error")
			}
		}
		i := strings.Index(p, "part ")
		return "- facts of " + p[i:i+len("part 1")], nil
	}
	return "A guide to the system. It covers setup and design.\n- point", nil
}

func (f *summaryLLM) ChatStream(context.Context, []llm.Message, llm.Options) (<-chan llm.StreamChunk, error) {
	return nil, errors.New("not used")
}

func (f *summaryLLM) Provider() llm.Provider { return llm.ProviderOpenAI }

func (f *summaryLLM) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.prompts {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}
	return n
}

func newSummaryFixture(model llm.Client, chunks []*models.Chunk) (*DocumentService, *memSummaries) {
	cfg := &config.Config{}
	cfg.KnowledgeBase.SummarizeDocuments = true
	base := map[llm.Provider]llm.Client{}
	if model != nil {
		base[llm.ProviderOpenAI] = model
	}
	svc := NewDocumentService(nil, &memChunks{chunks: chunks}, nil, nil, nil, nil, nil, nil, base, nil, cfg)
	sums := newMemSummaries()
	svc.SetSummaries(sums)
	return svc, sums
}

// bookChunks is a document of n chunks of size chars, with a new heading
// every perHeading chunks.
func bookChunks(doc string, n, size, perHeading int) []*models.Chunk {
	out := make([]*models.Chunk, n)
	for i := range out {
		out[i] = &models.Chunk{
			ID: fmt.Sprintf("%s-c%d", doc, i), DocumentID: doc, ChunkIndex: i,
			Content:  fmt.Sprintf("chunk %d ", i) + strings.Repeat("x", size-10),
			Metadata: fmt.Sprintf(`{"section":"Chapter %d"}`, i/perHeading+1),
		}
	}
	return out
}

func TestPlanSections(t *testing.T) {
	// 100 chunks of 1,000 chars, a chapter every 10: ten 10k sections
	// along the chapters (half of the 16k target is reached at each).
	spans := planSections(bookChunks("d", 100, 1000, 10), 16000, 24)
	if len(spans) != 10 {
		t.Fatalf("%d sections, want 10 (one per chapter): %+v", len(spans), spans)
	}
	for i, sp := range spans {
		if sp.first != i*10 || sp.last != i*10+9 || sp.title != fmt.Sprintf("Chapter %d", i+1) {
			t.Errorf("section %d = %+v", i, sp)
		}
	}

	// No headings: runs of at most the target size, covering every chunk.
	spans = planSections(bookChunks("d", 100, 1000, 1000), 16000, 24)
	next := 0
	for _, sp := range spans {
		if sp.first != next {
			t.Fatalf("gap or overlap at %+v", sp)
		}
		if n := sp.last - sp.first + 1; n > 16 {
			t.Errorf("section of %d chunks is over the 16k target", n)
		}
		next = sp.last + 1
	}
	if next != 100 {
		t.Fatalf("sections end at %d, want 100", next)
	}

	// A huge document: the target grows so there are at most 24 sections.
	spans = planSections(bookChunks("d", 2000, 1000, 3), 16000, 24)
	if len(spans) > 24 || spans[0].first != 0 || spans[len(spans)-1].last != 1999 {
		t.Fatalf("%d sections, first %+v, last %+v", len(spans), spans[0], spans[len(spans)-1])
	}
	if len(spans[0].title) > maxSectionTitle+len("…") {
		t.Errorf("title not capped: %d chars", len(spans[0].title))
	}

	if planSections(nil, 16000, 24) != nil {
		t.Error("no chunks: no sections")
	}
}

func TestSummarizeStage_ShortDocumentIsOneCall(t *testing.T) {
	model := &summaryLLM{}
	svc, sums := newSummaryFixture(model, bookChunks("d1", 5, 500, 2))
	doc := &models.Document{ID: "d1", Title: "Guide"}
	if err := svc.summarizeStage(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	if len(model.prompts) != 1 || !strings.Contains(model.prompts[0], "the full text") {
		t.Fatalf("prompts = %d, want one call over the full text", len(model.prompts))
	}
	if sums.summaries["d1"] == "" || len(sums.sections["d1"]) != 0 {
		t.Errorf("summary %q, %d sections", sums.summaries["d1"], len(sums.sections["d1"]))
	}
}

func TestSummarizeStage_LongDocumentBySectionsAndResume(t *testing.T) {
	model := &summaryLLM{fail: map[string]bool{"part 3 of": true}}
	chunks := bookChunks("d1", 100, 1000, 10) // 10 sections
	svc, sums := newSummaryFixture(model, chunks)
	doc := &models.Document{ID: "d1", Title: "Guide"}

	// Part 3 fails: the others are saved and the document summary says
	// what is missing; the stage still succeeds.
	if err := svc.summarizeStage(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	if got := len(sums.sections["d1"]); got != 9 {
		t.Fatalf("%d sections saved, want 9", got)
	}
	last := model.prompts[len(model.prompts)-1]
	if !strings.Contains(last, "9 of its 10 parts") || !strings.Contains(last, "## Part 10 of 10: Chapter 10") {
		t.Errorf("document prompt does not list the parts it has:\n%s", last)
	}
	if sec := sums.sections["d1"][0]; sec.FirstChunk != 0 || sec.LastChunk != 9 || sec.Title != "Chapter 1" {
		t.Errorf("section 0 = %+v", sec)
	}

	// The retry only writes the missing part.
	model.fail = nil
	before := model.count("You are summarizing one part")
	if err := svc.summarizeStage(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	if n := model.count("You are summarizing one part") - before; n != 1 {
		t.Errorf("retry made %d section calls, want 1", n)
	}
	if len(sums.sections["d1"]) != 10 {
		t.Errorf("after retry: %d sections", len(sums.sections["d1"]))
	}
}

func TestSummarizeStage_NoModelAndLostLease(t *testing.T) {
	svc, sums := newSummaryFixture(nil, bookChunks("d1", 5, 500, 2))
	if err := svc.summarizeStage(context.Background(), &models.Document{ID: "d1"}); err != nil || len(sums.summaries) != 0 {
		t.Fatalf("without a model: err %v, %d summaries", err, len(sums.summaries))
	}

	svc, sums = newSummaryFixture(&summaryLLM{}, bookChunks("d1", 5, 500, 2))
	sums.saveErr = repository.ErrLeaseLost
	if err := svc.summarizeStage(context.Background(), &models.Document{ID: "d1"}); !errors.Is(err, repository.ErrLeaseLost) {
		t.Fatalf("err = %v, want ErrLeaseLost", err)
	}
}

func TestSummaryGist(t *testing.T) {
	cases := map[string]string{
		"A guide to Kafka. It covers topics.\n- point": "A guide to Kafka.",
		"## Overview\nmore":                            "Overview",
		"":                                             "",
		strings.Repeat("word ", 50):                    strings.TrimSpace(strings.Repeat("word ", 32)) + "…",
	}
	for in, want := range cases {
		if got := summaryGist(in, 160); got != want {
			t.Errorf("summaryGist(%.30q) = %q, want %q", in, got, want)
		}
	}
}

func TestCatalogLinesShowsGist(t *testing.T) {
	got := catalogLines([]catalogDoc{
		{Title: "Kafka.pdf", Summary: "Kafka operations handbook. Long text."},
		{Title: "Redis.md", Cited: true},
	})
	want := "D1: Kafka.pdf — Kafka operations handbook.\nD2: Redis.md (cited)"
	if got != want {
		t.Errorf("catalogLines =\n%q\nwant\n%q", got, want)
	}
}

func TestGatherDocuments_UsesStoredSummaries(t *testing.T) {
	chunks := append(bookChunks("long", 100, 1000, 10), bookChunks("short", 2, 300, 1)...)
	sums := newMemSummaries()
	for i := 0; i < 3; i++ {
		_ = sums.SaveSection(context.Background(), &models.DocumentSection{
			DocumentID: "long", Seq: i, Title: fmt.Sprintf("Chapter %d", i+1), Summary: fmt.Sprintf("- part %d facts", i+1),
		})
	}
	s := &ChatService{chunkRepo: &memChunks{chunks: chunks}, config: &config.Config{}}
	s.SetSummaries(sums)

	pCtx := &chatPipelineContext{
		request: &ChatRequest{KnowledgeBaseIDs: []string{"kb1"}},
		catalog: []catalogDoc{
			{ID: "long", Title: "Book.pdf", Summary: "A book about systems."},
			{ID: "short", Title: "Note.md", Summary: "A note."},
		},
	}
	s.gatherDocuments(context.Background(), pCtx, &QueryPlan{Op: PlanSummarize, DocumentIDs: []string{"long", "short"}})
	if len(pCtx.rerankResults) != 2 {
		t.Fatalf("%d sources", len(pCtx.rerankResults))
	}
	long, short := pCtx.rerankResults[0], pCtx.rerankResults[1]
	if long.MatchType != "summary" || !strings.Contains(long.Content, "A book about systems.") ||
		!strings.Contains(long.Content, "## Part 3: Chapter 3\n- part 3 facts") {
		t.Errorf("long document context (%s):\n%s", long.MatchType, long.Content)
	}
	if short.MatchType != "document" {
		t.Errorf("short document must be sent whole, got %s", short.MatchType)
	}
	if !strings.HasPrefix(pCtx.taskNote, taskSummarizeStored) {
		t.Errorf("task note = %q", pCtx.taskNote)
	}

	// Without a stored summary the long document falls back to excerpts.
	pCtx.catalog[0].Summary = ""
	s.gatherDocuments(context.Background(), pCtx, &QueryPlan{Op: PlanSummarize, DocumentIDs: []string{"long"}})
	if got := pCtx.rerankResults[0].MatchType; got != "excerpts" || pCtx.taskNote != taskSummarizePart {
		t.Errorf("without summary: %s, note %q", got, pCtx.taskNote)
	}
}

func TestStoredSummaryText_BudgetKeepsMatchingPassages(t *testing.T) {
	sums := newMemSummaries()
	for i := 0; i < 20; i++ {
		_ = sums.SaveSection(context.Background(), &models.DocumentSection{DocumentID: "d", Seq: i, Summary: strings.Repeat("s", 400)})
	}
	s := &ChatService{}
	s.SetSummaries(sums)
	hits := []*vectorstore.SearchResult{{Content: "the retention period is 7 days"}}
	text := s.storedSummaryText(context.Background(), catalogDoc{ID: "d", Summary: "Doc."}, hits, 3000)
	if len(text) > 3000 {
		t.Errorf("text is %d chars, over the 3000 budget", len(text))
	}
	if !strings.Contains(text, "the retention period is 7 days") || !strings.Contains(text, "## Part 1") {
		t.Errorf("missing passage or first part:\n%s", text)
	}
	if strings.Contains(text, "## Part 20") {
		t.Error("parts past the budget must be cut")
	}
}
