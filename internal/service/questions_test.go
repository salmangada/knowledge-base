package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// questionLLM answers question-generation prompts with one question per
// chunk, and records how many calls ran at once.
type questionLLM struct {
	delay    time.Duration
	inFlight atomic.Int32
	maxSeen  atomic.Int32
	calls    atomic.Int32
	// rateLimited makes the first n calls fail as a provider rate limit does.
	rateLimited atomic.Int32
	// failOn makes every call whose prompt contains it fail with failWith
	// (default: a 400, which is not retried).
	failOn, failWith string
	// garbled makes every reply unreadable.
	garbled bool
}

var chunkMarker = regexp.MustCompile(`(?m)^\[(\d+)\] `)

func (m *questionLLM) Chat(ctx context.Context, msgs []llm.Message, _ llm.Options) (string, error) {
	m.calls.Add(1)
	n := m.inFlight.Add(1)
	defer m.inFlight.Add(-1)
	for {
		seen := m.maxSeen.Load()
		if n <= seen || m.maxSeen.CompareAndSwap(seen, n) {
			break
		}
	}
	select {
	case <-time.After(m.delay):
	case <-ctx.Done():
		return "", ctx.Err()
	}
	prompt := msgs[len(msgs)-1].Content
	if m.rateLimited.Add(-1) >= 0 {
		return "", errors.New("openai: status 429 Too Many Requests")
	}
	if m.failOn != "" && strings.Contains(prompt, m.failOn) {
		if m.failWith != "" {
			return "", errors.New(m.failWith)
		}
		return "", errors.New("openai: status 400 invalid request")
	}
	if m.garbled {
		return "Sorry, I cannot help with that.", nil
	}
	var items []string
	for _, match := range chunkMarker.FindAllStringSubmatch(prompt, -1) {
		items = append(items, fmt.Sprintf(`{"index":%s,"questions":["What about chunk %s?"]}`, match[1], match[1]))
	}
	return `{"chunks":[` + strings.Join(items, ",") + `]}`, nil
}

func (m *questionLLM) ChatStream(context.Context, []llm.Message, llm.Options) (<-chan llm.StreamChunk, error) {
	return nil, errors.New("not used")
}

func (m *questionLLM) Provider() llm.Provider { return llm.ProviderOpenAI }

// questionFixture is a document service whose model is m, with question
// batches running `concurrency` at once, and a context that collects the
// step notes.
func questionFixture(t *testing.T, m *questionLLM, concurrency int) (*DocumentService, context.Context, *stepNotes) {
	t.Helper()
	f := newDocFixture(t, true)
	f.svc.base = map[llm.Provider]llm.Client{llm.ProviderOpenAI: m}
	f.svc.config.KnowledgeBase.QuestionConcurrency = concurrency
	notes := &stepNotes{m: map[string]any{}}
	return f.svc, context.WithValue(context.Background(), stepNotesKey{}, notes), notes
}

func someChunks(n int) []*models.Chunk {
	chunks := make([]*models.Chunk, n)
	for i := range chunks {
		chunks[i] = &models.Chunk{ID: fmt.Sprintf("c%d", i), ChunkIndex: i, Content: fmt.Sprintf("chunk text %d", i), Metadata: "{}"}
	}
	return chunks
}

// savedChunks collects the chunks each save call stores.
type savedChunks struct {
	mu  sync.Mutex
	ids map[string]bool
	err error
}

func (s *savedChunks) save(batch []*models.Chunk) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	for _, c := range batch {
		if len(chunksWithoutQuestions([]*models.Chunk{c})) != 0 {
			return fmt.Errorf("chunk %s saved without being marked as answered", c.ID)
		}
		s.ids[c.ID] = true
	}
	return nil
}

func TestQuestions_TheModelSeesAllOfAJoinedChunk(t *testing.T) {
	m := &questionLLM{failOn: "the last section"}
	svc, ctx, _ := questionFixture(t, m, 1)
	chunks := someChunks(1)
	chunks[0].Content = strings.Repeat("word ", 125) + "the last section"
	if err := svc.enrichChunksWithQuestions(ctx, mkDoc("d1", "A", "kbA", models.DocStatusProcessing), chunks, (&savedChunks{ids: map[string]bool{}}).save); err == nil {
		t.Error("the end of a 640-character chunk is not in the prompt")
	}
}

func TestQuestions_BatchesRunInParallelUpToTheLimit(t *testing.T) {
	m := &questionLLM{delay: 30 * time.Millisecond}
	svc, ctx, notes := questionFixture(t, m, 4)
	saved := &savedChunks{ids: map[string]bool{}}

	started := time.Now()
	if err := svc.enrichChunksWithQuestions(ctx, mkDoc("d1", "A", "kbA", models.DocStatusProcessing), someChunks(120), saved.save); err != nil {
		t.Fatal(err)
	}
	if got := m.calls.Load(); got != 12 {
		t.Fatalf("%d calls for 120 chunks, want 12 (10 per call)", got)
	}
	if got := m.maxSeen.Load(); got != 4 {
		t.Fatalf("%d calls ran at once, want exactly the limit of 4", got)
	}
	// 12 calls of 30 ms, 4 at a time: about 90 ms, not 360 ms one by one.
	if took := time.Since(started); took > 300*time.Millisecond {
		t.Fatalf("took %s: batches did not overlap", took)
	}
	if len(saved.ids) != 120 {
		t.Fatalf("%d chunks saved with questions, want 120", len(saved.ids))
	}
	if notes.m["with_questions"] != 120 || notes.m["chunks"] != 120 || notes.m["concurrency"] != 4 {
		t.Fatalf("notes %v", notes.m)
	}
}

func TestQuestions_RateLimitedCallsAreRetried(t *testing.T) {
	old := questionRetryWait
	questionRetryWait = time.Millisecond
	t.Cleanup(func() { questionRetryWait = old })

	m := &questionLLM{}
	m.rateLimited.Store(2) // the first two calls are refused for the moment
	svc, ctx, notes := questionFixture(t, m, 1)
	saved := &savedChunks{ids: map[string]bool{}}
	if err := svc.enrichChunksWithQuestions(ctx, mkDoc("d1", "A", "kbA", models.DocStatusProcessing), someChunks(20), saved.save); err != nil {
		t.Fatal(err)
	}
	if len(saved.ids) != 20 {
		t.Fatalf("%d chunks saved, want all 20 after the retries", len(saved.ids))
	}
	if got := m.calls.Load(); got != 4 {
		t.Fatalf("%d calls, want 4: 2 refused + 2 batches", got)
	}
	if notes.m["retries"] != 2 || notes.m["failed_batches"] != nil {
		t.Fatalf("notes %v: want 2 retries and no failed batch", notes.m)
	}
}

// A batch whose model call failed leaves the stage unfinished: the other
// batches still run and are saved, the stage returns an error (so the queue
// retries it), and the retry asks only for the chunks still missing.
func TestQuestions_AFailedCallFailsTheStageAndOnlyItIsRetried(t *testing.T) {
	m := &questionLLM{failOn: "chunk text 13"} // the second batch (chunks 10-19)
	svc, ctx, notes := questionFixture(t, m, 3)
	saved := &savedChunks{ids: map[string]bool{}}
	doc := mkDoc("d1", "A", "kbA", models.DocStatusProcessing)
	chunks := someChunks(30)
	err := svc.enrichChunksWithQuestions(ctx, doc, chunks, saved.save)
	if err == nil || !strings.Contains(err.Error(), "missing for 10 of 30 chunks") || isPermanent(err) {
		t.Fatalf("err = %v, want a retryable error naming the 10 missing chunks", err)
	}
	if len(saved.ids) != 20 || saved.ids["c13"] || !saved.ids["c29"] {
		t.Fatalf("saved %d chunks; want the other 20, not batch 2", len(saved.ids))
	}
	if got := m.calls.Load(); got != 3 || notes.m["failed_batches"] != 1 {
		t.Fatalf("%d calls, notes %v: want 3 calls (a 400 is not retried) and 1 failed batch", got, notes.m)
	}

	// The retry (the chunks now carry what was saved) asks for batch 2 only.
	m.failOn = ""
	m.calls.Store(0)
	if err := svc.enrichChunksWithQuestions(ctx, doc, chunks, saved.save); err != nil {
		t.Fatal(err)
	}
	if got := m.calls.Load(); got != 1 || !saved.ids["c13"] || len(chunksWithoutQuestions(chunks)) != 0 {
		t.Fatalf("%d calls on retry, want 1, for the missing batch only", got)
	}
}

// A reply that answers none of the chunks is final for them: they are saved
// with an empty list and not asked again, so one odd batch cannot keep a
// document from finishing.
func TestQuestions_AnUnreadableReplyIsNotAskedAgain(t *testing.T) {
	m := &questionLLM{garbled: true}
	svc, ctx, notes := questionFixture(t, m, 2)
	saved := &savedChunks{ids: map[string]bool{}}
	doc := mkDoc("d1", "A", "kbA", models.DocStatusProcessing)
	chunks := someChunks(20)
	if err := svc.enrichChunksWithQuestions(ctx, doc, chunks, saved.save); err != nil {
		t.Fatal(err)
	}
	if len(saved.ids) != 20 || notes.m["without_questions"] != 20 {
		t.Fatalf("saved %d, notes %v: want all 20 saved as answered without questions", len(saved.ids), notes.m)
	}
	m.calls.Store(0)
	if err := svc.enrichChunksWithQuestions(ctx, doc, chunks, saved.save); err != nil || m.calls.Load() != 0 {
		t.Fatalf("second run made %d calls (%v), want none", m.calls.Load(), err)
	}
}

// A used-up quota fails the document at once: waiting does not help.
func TestQuestions_UsedUpQuotaIsPermanent(t *testing.T) {
	m := &questionLLM{failOn: "chunk text", failWith: "openai: status 429: You exceeded your current quota (insufficient_quota)"}
	svc, ctx, notes := questionFixture(t, m, 2)
	err := svc.enrichChunksWithQuestions(ctx, mkDoc("d1", "A", "kbA", models.DocStatusProcessing), someChunks(20),
		(&savedChunks{ids: map[string]bool{}}).save)
	if err == nil || !isPermanent(err) || !strings.Contains(err.Error(), "quota") {
		t.Fatalf("err = %v, want a permanent quota error", err)
	}
	if got := m.calls.Load(); got != 2 || notes.m["retries"] != nil {
		t.Fatalf("%d calls, notes %v: want 2 calls and no retries", got, notes.m)
	}
}

func TestQuestions_AFailedSaveStopsTheStage(t *testing.T) {
	m := &questionLLM{delay: 5 * time.Millisecond}
	svc, ctx, _ := questionFixture(t, m, 2)
	saved := &savedChunks{ids: map[string]bool{}, err: errors.New("db down")}
	err := svc.enrichChunksWithQuestions(ctx, mkDoc("d1", "A", "kbA", models.DocStatusProcessing), someChunks(500), saved.save)
	if err == nil || !strings.Contains(err.Error(), "db down") {
		t.Fatalf("want the save error, got %v", err)
	}
	// 50 batches, 2 at a time: the stage stops at the first failed save
	// instead of asking the model for every batch.
	if got := m.calls.Load(); got > 4 {
		t.Fatalf("%d model calls after the save failed, want at most 4", got)
	}
}

func TestQuestions_ResumeSkipsChunksThatHaveQuestions(t *testing.T) {
	m := &questionLLM{}
	svc, ctx, notes := questionFixture(t, m, 8)
	chunks := someChunks(25)
	for _, c := range chunks[:15] {
		c.Metadata = `{"questions":["earlier"]}`
	}
	saved := &savedChunks{ids: map[string]bool{}}
	if err := svc.enrichChunksWithQuestions(ctx, mkDoc("d1", "A", "kbA", models.DocStatusProcessing), chunks, saved.save); err != nil {
		t.Fatal(err)
	}
	if got := m.calls.Load(); got != 1 || len(saved.ids) != 10 {
		t.Fatalf("%d calls and %d saved, want 1 call for the 10 chunks without questions", got, len(saved.ids))
	}
	if notes.m["already_done"] != 15 {
		t.Fatalf("notes %v", notes.m)
	}
}

func TestTransientModelError(t *testing.T) {
	for msg, want := range map[string]bool{
		"openai: status 429 Too Many Requests":       true,
		"status 429: insufficient_quota":             false,
		"claude: overloaded_error":                   true,
		"gemini: 503 Service Unavailable":            true,
		"Rate limit reached for gpt-4o-mini":         true,
		"openai: status 401 invalid api key":         false,
		"openai: status 400 context_length_exceeded": false,
	} {
		if got := transientModelError(errors.New(msg)); got != want {
			t.Errorf("%q: transient = %v, want %v", msg, got, want)
		}
	}
}
