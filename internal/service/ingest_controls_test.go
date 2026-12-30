package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/panjf2000/ants/v2"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
	"github.com/salman/knowledge-base/migrations"
)

// These tests run the real queue on Postgres and Qdrant, with fake
// DocReader, embedding and model servers that count every call, so "made no
// model calls" is measured, not assumed.

// controlsFixture is one user's knowledge base with one queued document of
// nChunks chunks, and a service whose model is m.
type controlsFixture struct {
	t      *testing.T
	db     *sqlx.DB
	q      *vectorstore.QdrantStore
	parser *fakeParser
	emb    *fakeEmbeddings
	model  *questionLLM
	docs   repository.DocumentRepository
	chunks repository.ChunkRepository
	kbID   string
	doc    *models.Document
	cfg    *config.Config
	svc    *DocumentService
	opts   IngestOptions
}

func newControlsFixture(t *testing.T, nChunks int, m *questionLLM, adjust func(*config.Config)) *controlsFixture {
	t.Helper()
	f := &controlsFixture{t: t, db: migratedDB(t), q: testQdrant(t), model: m}
	var batch []string
	for i := 0; i < nChunks; i++ {
		batch = append(batch, fmt.Sprintf("chunk text %d", i))
	}
	f.parser = &fakeParser{batches: [][]string{batch}, total: int32(nChunks)}
	f.emb = &fakeEmbeddings{}
	srv := httptest.NewServer(f.emb)
	t.Cleanup(srv.Close)

	f.docs = repository.NewDocumentRepository(f.db)
	f.chunks = repository.NewChunkRepository(f.db)
	f.kbID = uuid.NewString()
	if _, err := f.db.Exec(`INSERT INTO knowledge_bases (id, user_id, name) VALUES ($1, 'A', 'kb')`, f.kbID); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.txt")
	if err := os.WriteFile(path, []byte("some text"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.doc = &models.Document{
		ID: uuid.NewString(), KnowledgeBaseID: f.kbID, UserID: "A", Title: "Doc", FileName: "doc.txt",
		FileType: "txt", FilePath: path, FileSize: 9, Status: models.DocStatusPending,
	}
	if err := f.docs.Create(context.Background(), f.doc); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.q.DeleteByDocumentID(context.Background(), 4, f.doc.ID) })

	f.cfg = &config.Config{}
	f.cfg.Storage.UploadDir = dir
	f.cfg.KnowledgeBase.ChunkSize = 500
	f.cfg.KnowledgeBase.QuestionConcurrency = 1
	if adjust != nil {
		adjust(f.cfg)
	}
	f.svc = f.service("fake-a", srv.URL)
	f.opts = IngestOptions{Workers: 1, Lease: time.Minute}
	return f
}

// service builds a document service whose embedder reports model.
func (f *controlsFixture) service(model, url string) *DocumentService {
	pool, err := ants.NewPool(1)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(pool.Release)
	embedding := NewEmbeddingService(EmbeddingConfig{
		Provider: EmbeddingProviderOpenAICompatible, BaseURL: url, Model: model,
		Dimension: 4, BatchSize: 50, Pool: pool, NeedsKey: true,
	})
	base := map[llm.Provider]llm.Client{}
	if f.model != nil {
		base[llm.ProviderOpenAI] = f.model
	}
	svc := NewDocumentService(f.docs, f.chunks, repository.NewKnowledgeBaseRepository(f.db), nil, nil, embedding, f.q, nil,
		base, fakeUserKeys{ready: Readiness{Embedding: true}}, f.cfg)
	svc.docReader = startFakeParser(f.t, f.parser)
	svc.wake = func() {}
	return svc
}

// run claims the document and processes it to the end of this attempt.
func (f *controlsFixture) run() {
	f.t.Helper()
	claimed, err := f.docs.ClaimNext(context.Background(), f.opts.Lease, 0)
	if err != nil {
		f.t.Fatalf("claim: %v", err)
	}
	f.svc.runClaimed(context.Background(), claimed, f.opts)
}

func (f *controlsFixture) get() *models.Document {
	f.t.Helper()
	var d models.Document
	if err := f.db.Get(&d, `SELECT * FROM documents WHERE id = $1`, f.doc.ID); err != nil {
		f.t.Fatal(err)
	}
	return &d
}

func (f *controlsFixture) nothingToClaim(why string) {
	f.t.Helper()
	if _, err := f.docs.ClaimNext(context.Background(), f.opts.Lease, 0); !errors.Is(err, repository.ErrNotFound) {
		f.t.Fatalf("%s: the queue claimed the document (%v)", why, err)
	}
}

func (f *controlsFixture) chunksWithoutQuestions() int {
	f.t.Helper()
	all, err := f.chunks.ListByDocumentID(context.Background(), f.doc.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return len(chunksWithoutQuestions(all))
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Pause stops a running document at once and keeps it paused, across a
// restart too; Resume continues where it stopped without redoing anything.
func TestIngestControls_PauseAndResume(t *testing.T) {
	m := &questionLLM{delay: 40 * time.Millisecond}
	f := newControlsFixture(t, 100, m, nil) // 10 question batches, one at a time

	done := make(chan struct{})
	go func() { defer close(done); f.run() }()
	waitUntil(t, "the first question calls", func() bool { return m.calls.Load() >= 3 })
	paused, err := f.svc.Pause(context.Background(), "A", f.doc.ID)
	if err != nil || paused.Status != models.DocStatusPaused {
		t.Fatalf("pause: %v, %v", paused, err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the worker kept running after the pause")
	}
	callsBefore := m.calls.Load()
	if callsBefore >= 10 {
		t.Fatalf("%d question calls: the pause did not stop the stage", callsBefore)
	}
	d := f.get()
	if d.Status != models.DocStatusPaused || d.Stage != models.StageParsed || d.ErrorMessage != pausedByOwner {
		t.Fatalf("after pause: %s stage %q %q", d.Status, d.Stage, d.ErrorMessage)
	}
	f.nothingToClaim("paused")
	time.Sleep(50 * time.Millisecond)
	if m.calls.Load() != callsBefore {
		t.Fatal("model calls continued after the pause")
	}

	// A new process (an app restart) leaves it paused too.
	f.svc = f.service("fake-a", "")
	f.nothingToClaim("paused, after a restart")

	if _, err := f.svc.Pause(context.Background(), "A", f.doc.ID); !errors.Is(err, ErrDocNotPausable) {
		t.Fatalf("pausing a paused document: %v", err)
	}

	missing := f.chunksWithoutQuestions()
	srv := httptest.NewServer(f.emb)
	defer srv.Close()
	f.svc = f.service("fake-a", srv.URL)
	if _, err := f.svc.Process(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatalf("resume: %v", err)
	}
	m.calls.Store(0)
	f.run()

	d = f.get()
	if d.Status != models.DocStatusReady {
		t.Fatalf("after resume: %s %q", d.Status, d.ErrorMessage)
	}
	if f.parser.calls != 1 {
		t.Fatalf("parsed %d times, want 1", f.parser.calls)
	}
	if want := int32((missing + 9) / 10); m.calls.Load() != want {
		t.Fatalf("resume made %d question calls, want %d: only for the %d chunks still without questions", m.calls.Load(), want, missing)
	}
	if f.chunksWithoutQuestions() != 0 {
		t.Fatal("chunks left without questions")
	}
}

// Deleting a document stops its worker at once, not at the next renewal.
func TestIngestControls_DeleteStopsTheWorker(t *testing.T) {
	m := &questionLLM{delay: 40 * time.Millisecond}
	f := newControlsFixture(t, 100, m, nil)
	done := make(chan struct{})
	go func() { defer close(done); f.run() }()
	waitUntil(t, "the first question call", func() bool { return m.calls.Load() >= 1 })
	if err := f.svc.Delete(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the worker kept running after the delete")
	}
	if n := m.calls.Load(); n > 3 {
		t.Fatalf("%d question calls: the delete did not stop the stage", n)
	}
	var left int
	if err := f.db.Get(&left, `SELECT COUNT(*) FROM chunks WHERE document_id = $1`, f.doc.ID); err != nil || left != 0 {
		t.Fatalf("%d chunks left after the delete (%v)", left, err)
	}
}

// The cost guard pauses a large document before its first question call,
// with an estimate; resuming approves it and it is not paused again.
func TestIngestControls_CostGuard(t *testing.T) {
	m := &questionLLM{}
	f := newControlsFixture(t, 50, m, func(c *config.Config) { c.KnowledgeBase.QuestionConfirmChunks = 20 })
	f.run()

	d := f.get()
	if d.Status != models.DocStatusPaused || d.Stage != models.StageParsed {
		t.Fatalf("over the limit: %s stage %q, want paused before questions", d.Status, d.Stage)
	}
	if !strings.Contains(d.ErrorMessage, "50 chunks need about 5 model calls") {
		t.Fatalf("message %q must give the estimate", d.ErrorMessage)
	}
	if m.calls.Load() != 0 {
		t.Fatalf("%d model calls before approval, want 0", m.calls.Load())
	}
	ov, err := f.svc.Overview(context.Background(), "A", f.doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := ov.Trace[len(ov.Trace)-1]
	if last.Stage != models.StepQuestions || last.Status != models.StepPaused || last.Detail["estimated_calls"] != float64(5) {
		t.Fatalf("last trace step %+v, want questions paused with the estimate", last)
	}
	f.nothingToClaim("paused by the cost guard")

	if _, err := f.svc.Process(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	f.run()
	if d := f.get(); d.Status != models.DocStatusReady || m.calls.Load() != 5 {
		t.Fatalf("after approval: %s with %d calls, want ready with 5", d.Status, m.calls.Load())
	}
}

// A retry of a failed document does not approve its cost: the guard still
// stops it, since its owner has not seen the estimate.
func TestIngestControls_RetryDoesNotSkipTheCostGuard(t *testing.T) {
	f := newControlsFixture(t, 50, &questionLLM{}, func(c *config.Config) { c.KnowledgeBase.QuestionConfirmChunks = 20 })
	if _, err := f.db.Exec(`UPDATE documents SET status = 'failed' WHERE id = $1`, f.doc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Process(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	f.run()
	if d := f.get(); d.Status != models.DocStatusPaused {
		t.Fatalf("retried: %s, want paused by the cost guard", d.Status)
	}
}

// Start over is the one action that discards: the document is parsed again
// from scratch, and a ready one stops counting until it is ready again.
func TestIngestControls_StartOver(t *testing.T) {
	m := &questionLLM{}
	f := newControlsFixture(t, 30, m, nil)
	f.run()
	count := func() int {
		var n int
		if err := f.db.Get(&n, `SELECT doc_count FROM knowledge_bases WHERE id = $1`, f.kbID); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if d := f.get(); d.Status != models.DocStatusReady || count() != 1 {
		t.Fatalf("first run: %s, count %d", d.Status, count())
	}

	if _, err := f.svc.StartOver(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	d := f.get()
	if d.Status != models.DocStatusPending || d.Stage != models.StageNone || string(d.IngestTrace) != "[]" || count() != 0 {
		t.Fatalf("after start over: %s stage %q trace %s count %d", d.Status, d.Stage, d.IngestTrace, count())
	}
	m.calls.Store(0)
	f.run()
	if d := f.get(); d.Status != models.DocStatusReady || count() != 1 {
		t.Fatalf("second run: %s, count %d", d.Status, count())
	}
	if f.parser.calls != 2 || m.calls.Load() != 3 {
		t.Fatalf("parsed %d times with %d question calls, want everything done again (2, 3)", f.parser.calls, m.calls.Load())
	}
	var chunks int
	if err := f.db.Get(&chunks, `SELECT COUNT(*) FROM chunks WHERE document_id = $1`, f.doc.ID); err != nil {
		t.Fatal(err)
	}
	if chunks != 30 {
		t.Fatalf("%d chunks after starting over, want 30: the first run's chunks must be removed", chunks)
	}
	if _, err := f.svc.StartOver(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatalf("a ready document can always start over: %v", err)
	}
}

// Vectors of two embedding models are never mixed: resuming with another
// model embeds the whole document again.
func TestIngestControls_EmbeddingModelChangeEmbedsAgain(t *testing.T) {
	f := newControlsFixture(t, 120, nil, nil)
	f.run()
	if d := f.get(); d.Status != models.DocStatusReady || d.EmbeddingModel != "openai-compatible/fake-a@4" {
		t.Fatalf("first run: %s, model %q", d.Status, d.EmbeddingModel)
	}

	// Back to before embedding (as a resume would be), with another model.
	if _, err := f.db.Exec(`UPDATE documents SET status = 'pending', stage = 'enriched' WHERE id = $1`, f.doc.ID); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(f.emb)
	defer srv.Close()
	f.emb.reset(false)
	f.svc = f.service("fake-b", srv.URL)
	f.run()

	d := f.get()
	if d.Status != models.DocStatusReady || d.EmbeddingModel != "openai-compatible/fake-b@4" {
		t.Fatalf("after the model change: %s, model %q", d.Status, d.EmbeddingModel)
	}
	if got := f.emb.embeddedTexts(); got != 120 {
		t.Fatalf("embedded %d chunks with the new model, want all 120", got)
	}
	ov, err := f.svc.Overview(context.Background(), "A", f.doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	var again bool
	for _, st := range ov.Trace {
		if st.Stage == models.StepEmbed && st.Detail["embedded_again"] != nil {
			again = true
		}
	}
	if !again {
		t.Fatal("the trace must say why the document was embedded again")
	}
}

// renewFails is a document repository whose lease renewals always fail, as
// when the database cannot be reached from this worker.
type renewFails struct {
	repository.DocumentRepository
	tries atomic.Int32
}

func (r *renewFails) RenewLease(context.Context, string, string, time.Duration) (bool, error) {
	r.tries.Add(1)
	return false, errors.New("connection refused")
}

// A worker that cannot renew its lease stops itself before the lease can
// run out, so no other worker can take the document over while it writes.
func TestKeepLease_StopsBeforeTheLeaseRunsOut(t *testing.T) {
	repo := &renewFails{}
	svc := &DocumentService{docRepo: repo}
	const lease = 200 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lost atomic.Bool
	started := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.keepLease(ctx, &models.Document{ID: "d"}, lease, &lost, cancel)
	}()
	select {
	case <-done:
	case <-time.After(2 * lease):
		t.Fatal("the worker kept working without a lease")
	}
	took := time.Since(started)
	if !lost.Load() || ctx.Err() == nil {
		t.Fatal("the work must be stopped")
	}
	if took >= lease {
		t.Fatalf("stopped after %s, want before the %s lease runs out", took, lease)
	}
	if repo.tries.Load() < 2 {
		t.Fatalf("gave up after %d renewal tries, want it to keep trying until ¾ of the lease", repo.tries.Load())
	}
}

func TestIngestControls_Resummarize(t *testing.T) {
	m := &questionLLM{}
	f := newControlsFixture(t, 30, m, func(c *config.Config) { c.KnowledgeBase.SummarizeDocuments = true })
	f.svc.keys = fakeUserKeys{ready: Readiness{Embedding: true, Model: true}}
	f.svc.SetSummaries(repository.NewSummaryRepository(f.db))
	f.run()
	first := f.get()
	if first.Status != models.DocStatusReady || first.Summary == "" {
		t.Fatalf("first run: %s, summary %q, trace %s", first.Status, first.Summary, first.IngestTrace)
	}

	if _, err := f.svc.Resummarize(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	if d := f.get(); d.Status != models.DocStatusPending || d.Stage != models.StageEmbedded || d.Summary != "" {
		t.Fatalf("after asking: %s stage %q summary %q", d.Status, d.Stage, d.Summary)
	}
	if _, err := f.svc.Resummarize(context.Background(), "A", f.doc.ID); !errors.Is(err, ErrDocNotReady) {
		t.Fatalf("asking again while queued: %v, want ErrDocNotReady", err)
	}

	m.calls.Store(0)
	f.run()
	d := f.get()
	var count int
	if err := f.db.Get(&count, `SELECT doc_count FROM knowledge_bases WHERE id = $1`, f.kbID); err != nil {
		t.Fatal(err)
	}
	if d.Status != models.DocStatusReady || d.Summary == "" || count != 1 {
		t.Fatalf("second run: %s, summary %q, count %d", d.Status, d.Summary, count)
	}
	if f.parser.calls != 1 || m.calls.Load() != 1 || f.chunksWithoutQuestions() != 0 {
		t.Fatalf("parsed %d times with %d model calls, want 1 parse and only the summary call", f.parser.calls, m.calls.Load())
	}

	f.cfg.KnowledgeBase.SummarizeDocuments = false
	if _, err := f.svc.Resummarize(context.Background(), "A", f.doc.ID); !errors.Is(err, ErrSummariesOff) {
		t.Fatalf("with summaries off: %v, want ErrSummariesOff", err)
	}
}

func TestIngestControls_FailedSummaryLeavesANotice(t *testing.T) {
	m := &questionLLM{failOn: "Write the summary of the whole document"}
	f := newControlsFixture(t, 30, m, func(c *config.Config) { c.KnowledgeBase.SummarizeDocuments = true })
	f.svc.keys = fakeUserKeys{ready: Readiness{Embedding: true, Model: true}}
	f.svc.SetSummaries(repository.NewSummaryRepository(f.db))
	f.run()
	d := f.get()
	if d.Status != models.DocStatusReady || !strings.HasPrefix(d.ErrorMessage, "Summary failed: ") || !strings.Contains(d.ErrorMessage, "Summarize again") {
		t.Fatalf("after a failed summary: %s with message %q, want ready with a notice", d.Status, d.ErrorMessage)
	}

	m.failOn = ""
	if _, err := f.svc.Resummarize(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	f.run()
	if d := f.get(); d.Status != models.DocStatusReady || d.ErrorMessage != "" || d.Summary == "" {
		t.Fatalf("after summarizing again: %s, message %q, summary %q", d.Status, d.ErrorMessage, d.Summary)
	}
}

func TestReadyNotice(t *testing.T) {
	step := func(stage, status, err string) models.IngestStep {
		return models.IngestStep{Stage: stage, Status: status, Error: err}
	}
	raw := func(steps ...models.IngestStep) []byte {
		b, _ := json.Marshal(steps)
		return b
	}
	cases := []struct {
		name  string
		trace []byte
		want  string
	}{
		{"no trace", nil, ""},
		{"no summary step", raw(step("embed", "ok", "")), ""},
		{"summary done", raw(step("summarize", "ok", "")), ""},
		{"summary failed", raw(step("summarize", "failed", "quota used up")), "Summary failed: quota used up Search and chat work without it; use Summarize again to retry."},
		{"failed, then done again", raw(step("summarize", "failed", "x"), step("finalize", "ok", ""), step("summarize", "ok", "")), ""},
		{"an earlier embed failure does not count", raw(step("embed", "failed", "402"), step("summarize", "ok", "")), ""},
	}
	for _, c := range cases {
		if got := readyNotice(c.trace); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestMigration_BackfillsReadyNotices(t *testing.T) {
	db := migratedDB(t)
	sql, err := fs.ReadFile(migrations.UpFS, "000017_backfill_ready_notice.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	kb := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO knowledge_bases (id, user_id, name) VALUES ($1, 'A', 'kb')`, kb); err != nil {
		t.Fatal(err)
	}
	add := func(status, trace string) string {
		id := uuid.NewString()
		if _, err := db.Exec(`INSERT INTO documents (id, knowledge_base_id, user_id, title, file_name, file_type, file_path, file_size, status, ingest_trace)
			VALUES ($1, $2, 'A', 'd', 'd.md', 'md', 'x', 1, $3, $4::jsonb)`, id, kb, status, trace); err != nil {
			t.Fatal(err)
		}
		return id
	}
	failed := add("ready", `[{"stage":"summarize","status":"failed","error":"credits are depleted"},{"stage":"finalize","status":"ok"}]`)
	retried := add("ready", `[{"stage":"summarize","status":"failed","error":"x"},{"stage":"summarize","status":"ok"}]`)
	notReady := add("failed", `[{"stage":"summarize","status":"failed","error":"x"}]`)
	if _, err := db.Exec(string(sql)); err != nil {
		t.Fatal(err)
	}
	msg := func(id string) string {
		var m string
		if err := db.Get(&m, `SELECT error_message FROM documents WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if got, want := msg(failed), readyNotice([]byte(`[{"stage":"summarize","status":"failed","error":"credits are depleted"}]`)); got != want {
		t.Fatalf("failed summary: %q, want %q (the same notice CompleteIngest writes)", got, want)
	}
	if msg(retried) != "" || msg(notReady) != "" {
		t.Fatalf("summarized again: %q; not ready: %q; want both left alone", msg(retried), msg(notReady))
	}
}
