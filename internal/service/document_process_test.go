package service

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// fakeDocRepo is an in-memory DocumentRepository. SetStatusIf takes the mutex
// so it behaves like the atomic SQL UPDATE ... WHERE status = ANY(...).
type fakeDocRepo struct {
	repository.DocumentRepository
	mu      sync.Mutex
	docs    map[string]*models.Document
	deleted []string
	// deletedKBs: knowledge bases ListInDeletedKnowledgeBases treats as deleted.
	deletedKBs map[string]bool
	// limitErr, when set, is what both limit checks return.
	limitErr error
}

func (r *fakeDocRepo) CheckUploadLimits(context.Context, string, string, int64, repository.UploadLimits) error {
	return r.limitErr
}

// CreateChecked follows the SQL version: a same-hash document in the KB, in
// any status, is a duplicate.
func (r *fakeDocRepo) CreateChecked(_ context.Context, d *models.Document, _ repository.UploadLimits) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if d.ContentHash != "" {
		for _, e := range r.docs {
			if e.KnowledgeBaseID == d.KnowledgeBaseID && e.ContentHash == d.ContentHash {
				c := *e
				return &repository.DuplicateError{Existing: &c}
			}
		}
	}
	if r.limitErr != nil {
		return r.limitErr
	}
	c := *d
	r.docs[d.ID] = &c
	return nil
}

func newFakeDocRepo(docs ...*models.Document) *fakeDocRepo {
	r := &fakeDocRepo{docs: map[string]*models.Document{}}
	for _, d := range docs {
		c := *d
		r.docs[d.ID] = &c
	}
	return r
}

func (r *fakeDocRepo) Create(_ context.Context, d *models.Document) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := *d
	r.docs[d.ID] = &c
	return nil
}

func (r *fakeDocRepo) GetByID(_ context.Context, id string) (*models.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.docs[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	c := *d
	return &c, nil
}

func (r *fakeDocRepo) ListByKnowledgeBase(_ context.Context, kbID string, _, _ int) ([]*models.Document, int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*models.Document
	for _, d := range r.docs {
		if d.KnowledgeBaseID == kbID {
			c := *d
			out = append(out, &c)
		}
	}
	return out, int64(len(out)), nil
}

func (r *fakeDocRepo) ListByUserAndStatus(_ context.Context, userID, kbID string, st models.DocumentStatus) ([]*models.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*models.Document
	for _, d := range r.docs {
		if d.UserID == userID && d.Status == st && (kbID == "" || d.KnowledgeBaseID == kbID) {
			c := *d
			out = append(out, &c)
		}
	}
	return out, nil
}

// ResumeIf differs from SetStatusIf only in what the SQL keeps (stage,
// chunks, trace), which this fake does not reset either.
func (r *fakeDocRepo) ResumeIf(ctx context.Context, id string, from []models.DocumentStatus, to models.DocumentStatus) (bool, error) {
	return r.SetStatusIf(ctx, id, from, to)
}

func (r *fakeDocRepo) SetStatusIf(_ context.Context, id string, from []models.DocumentStatus, to models.DocumentStatus) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.docs[id]
	if !ok {
		return false, nil
	}
	for _, f := range from {
		if d.Status == f {
			d.Status = to
			d.ErrorMessage = ""
			return true, nil
		}
	}
	return false, nil
}

func (r *fakeDocRepo) UpdateStatus(_ context.Context, id string, st models.DocumentStatus, msg string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if d, ok := r.docs[id]; ok {
		d.Status, d.ErrorMessage = st, msg
	}
	return nil
}

func (r *fakeDocRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleted = append(r.deleted, id)
	delete(r.docs, id)
	return nil
}

func (r *fakeDocRepo) status(id string) models.DocumentStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.docs[id].Status
}

type fakeChunkRepo struct {
	repository.ChunkRepository
	mu           sync.Mutex
	deletedDocs  []string
	listedChunks int
}

func (r *fakeChunkRepo) DeleteByDocumentID(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deletedDocs = append(r.deletedDocs, id)
	return nil
}

func (r *fakeChunkRepo) ListByDocumentID(context.Context, string) ([]*models.Chunk, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.listedChunks++
	return nil, nil
}

type fakeKBRepo struct {
	repository.KnowledgeBaseRepository
	kbs        map[string]*models.KnowledgeBase
	mu         sync.Mutex
	deltas     []int
	deletedIDs []string
}

func (r *fakeKBRepo) GetByID(_ context.Context, id string) (*models.KnowledgeBase, error) {
	kb, ok := r.kbs[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	return kb, nil
}

func (r *fakeKBRepo) IncrementDocCount(_ context.Context, _ string, delta int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deltas = append(r.deltas, delta)
	return nil
}

type fakeUserKeys struct {
	ready Readiness
}

func (k fakeUserKeys) Readiness(context.Context, string) (Readiness, error) { return k.ready, nil }
func (k fakeUserKeys) WithUserKeys(ctx context.Context, userID string) (context.Context, error) {
	return WithEmbeddingKey(ctx, "key-of-"+userID), nil
}

type docFixture struct {
	svc    *DocumentService
	docs   *fakeDocRepo
	kbs    *fakeKBRepo
	chunks *fakeChunkRepo
	// woken receives one value per wake-up of the ingest queue.
	woken chan struct{}
	dir   string
}

func newDocFixture(t *testing.T, ready bool, docs ...*models.Document) *docFixture {
	t.Helper()
	f := &docFixture{
		docs:   newFakeDocRepo(docs...),
		chunks: &fakeChunkRepo{},
		woken:  make(chan struct{}, 16),
		dir:    t.TempDir(),
	}
	kbs := &fakeKBRepo{kbs: map[string]*models.KnowledgeBase{
		"kbA":  {ID: "kbA", UserID: "A"},
		"kbA2": {ID: "kbA2", UserID: "A"},
	}}
	f.kbs = kbs
	cfg := &config.Config{}
	cfg.Storage.UploadDir = f.dir
	f.svc = NewDocumentService(f.docs, f.chunks, kbs, nil, nil, nil, nil, nil,
		map[llm.Provider]llm.Client{}, fakeUserKeys{ready: Readiness{Embedding: ready}}, cfg)
	// No workers run in these tests: requests only queue the document and
	// wake the pool.
	f.svc.wake = func() { f.woken <- struct{}{} }
	f.svc.process = func(context.Context, *models.Document) error {
		t.Error("the pipeline must not run inside a request")
		return nil
	}
	return f
}

// waitCalled waits for a wake-up of the ingest queue.
func (f *docFixture) waitCalled(t *testing.T) {
	t.Helper()
	select {
	case <-f.woken:
	case <-time.After(2 * time.Second):
		t.Fatal("the ingest queue was not woken")
	}
}

// noCall checks that the ingest queue was not woken.
func (f *docFixture) noCall(t *testing.T) {
	t.Helper()
	select {
	case <-f.woken:
		t.Fatal("the ingest queue must not be woken")
	case <-time.After(100 * time.Millisecond):
	}
}

func mkDoc(id, user, kb string, st models.DocumentStatus) *models.Document {
	return &models.Document{ID: id, UserID: user, KnowledgeBaseID: kb, Status: st, FileName: id + ".txt"}
}

func upload(t *testing.T, svc *DocumentService, user, kb string) (*models.Document, error) {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("hello")
	hdr := &multipart.FileHeader{Filename: "a.txt", Size: 5}
	return svc.Upload(context.Background(), user, kb, nopFile{bytes.NewReader(buf.Bytes())}, hdr)
}

type nopFile struct{ *bytes.Reader }

func (nopFile) Close() error { return nil }

func TestUpload_NoEmbeddingKeyAwaits(t *testing.T) {
	f := newDocFixture(t, false)
	doc, err := upload(t, f.svc, "A", "kbA")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Status != models.DocStatusAwaitingKey {
		t.Fatalf("status = %s", doc.Status)
	}
	if f.docs.status(doc.ID) != models.DocStatusAwaitingKey {
		t.Fatal("stored status must be awaiting_key")
	}
	f.noCall(t)
}

func TestUpload_WithKeyProcesses(t *testing.T) {
	f := newDocFixture(t, true)
	doc, err := upload(t, f.svc, "A", "kbA")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Status != models.DocStatusPending {
		t.Fatalf("status = %s", doc.Status)
	}
	f.waitCalled(t)
	if f.docs.status(doc.ID) != models.DocStatusPending {
		t.Fatal("stored status must be pending, for a worker to claim")
	}
}

func TestProcess_FromAwaitingAndFailed(t *testing.T) {
	for _, st := range []models.DocumentStatus{models.DocStatusAwaitingKey, models.DocStatusFailed} {
		f := newDocFixture(t, true, mkDoc("d1", "A", "kbA", st))
		doc, err := f.svc.Process(context.Background(), "A", "d1")
		if err != nil {
			t.Fatalf("%s: %v", st, err)
		}
		if doc.Status != models.DocStatusPending {
			t.Fatalf("%s: returned status %s", st, doc.Status)
		}
		f.waitCalled(t)
		f.noCall(t)
		if doc.Stage != models.StageNone {
			t.Fatalf("%s: reprocessing must restart from the first stage, got %q", st, doc.Stage)
		}
	}
}

func TestProcess_SecondCallConflicts(t *testing.T) {
	f := newDocFixture(t, true, mkDoc("d1", "A", "kbA", models.DocStatusAwaitingKey))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.svc.Process(context.Background(), "A", "d1")
		}(i)
	}
	wg.Wait()
	ok, conflict := 0, 0
	for _, e := range errs {
		switch {
		case e == nil:
			ok++
		case errors.Is(e, ErrDocNotProcessable):
			conflict++
		default:
			t.Fatalf("unexpected error: %v", e)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("ok=%d conflict=%d", ok, conflict)
	}
	f.waitCalled(t)
	f.noCall(t)
	if ErrDocNotProcessable.Error() != "This document is already being processed" {
		t.Fatal("wrong message")
	}
}

func TestProcess_OtherUsersDocIs404(t *testing.T) {
	f := newDocFixture(t, true, mkDoc("d1", "A", "kbA", models.DocStatusAwaitingKey))
	if _, err := f.svc.Process(context.Background(), "B", "d1"); !errors.Is(err, ErrDocNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, err := f.svc.Process(context.Background(), "A", "nope"); !errors.Is(err, ErrDocNotFound) {
		t.Fatalf("missing: %v", err)
	}
	f.noCall(t)
	if f.docs.status("d1") != models.DocStatusAwaitingKey {
		t.Fatal("status must be unchanged")
	}
}

func TestProcess_NotReady(t *testing.T) {
	f := newDocFixture(t, false, mkDoc("d1", "A", "kbA", models.DocStatusAwaitingKey))
	if _, err := f.svc.Process(context.Background(), "A", "d1"); !errors.Is(err, ErrNeedEmbeddingKey) {
		t.Fatalf("err = %v", err)
	}
	f.noCall(t)
	if f.docs.status("d1") != models.DocStatusAwaitingKey {
		t.Fatal("status must be unchanged")
	}
}

func TestProcessPending_CountsAndScopesKB(t *testing.T) {
	f := newDocFixture(t, true,
		mkDoc("a1", "A", "kbA", models.DocStatusAwaitingKey),
		mkDoc("a2", "A", "kbA2", models.DocStatusAwaitingKey),
		mkDoc("a3", "A", "kbA", models.DocStatusReady),
		mkDoc("b1", "B", "kbB", models.DocStatusAwaitingKey),
	)
	n, err := f.svc.ProcessPending(context.Background(), "A", "kbA")
	if err != nil || n != 1 {
		t.Fatalf("scoped: %d, %v", n, err)
	}
	f.waitCalled(t)
	n, err = f.svc.ProcessPending(context.Background(), "A", "")
	if err != nil || n != 1 {
		t.Fatalf("all: %d, %v", n, err)
	}
	f.waitCalled(t)
	if f.docs.status("b1") != models.DocStatusAwaitingKey {
		t.Fatal("another user's document must not be touched")
	}
	if _, err := f.svc.ProcessPending(context.Background(), "A", "kbB"); !errors.Is(err, ErrKBNotFound) {
		t.Fatalf("foreign kb: %v", err)
	}
	f2 := newDocFixture(t, false)
	if _, err := f2.svc.ProcessPending(context.Background(), "A", ""); !errors.Is(err, ErrNeedEmbeddingKey) {
		t.Fatalf("not ready: %v", err)
	}
}

func TestOwnership_OtherUser404(t *testing.T) {
	f := newDocFixture(t, true, mkDoc("d1", "A", "kbA", models.DocStatusReady))
	f.docs.docs["d1"].FilePath = filepath.Join(f.dir, "keep.txt")
	if err := os.WriteFile(f.docs.docs["d1"].FilePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if _, err := upload(t, f.svc, "B", "kbA"); !errors.Is(err, ErrKBNotFound) {
		t.Fatalf("upload: %v", err)
	}
	if entries, _ := os.ReadDir(f.dir); len(entries) != 1 {
		t.Fatalf("no file may be written for a foreign KB, dir has %d entries", len(entries))
	}
	if _, _, err := f.svc.List(ctx, "B", "kbA", 1, 20); !errors.Is(err, ErrKBNotFound) {
		t.Fatalf("list: %v", err)
	}
	if _, err := f.svc.Get(ctx, "B", "d1"); !errors.Is(err, ErrDocNotFound) {
		t.Fatalf("get: %v", err)
	}
	if _, _, err := f.svc.ChunkPage(ctx, "B", "d1", "", 0, 50); !errors.Is(err, ErrDocNotFound) {
		t.Fatalf("chunks: %v", err)
	}
	if _, err := f.svc.Overview(ctx, "B", "d1"); !errors.Is(err, ErrDocNotFound) {
		t.Fatalf("overview: %v", err)
	}
	if err := f.svc.Delete(ctx, "B", "d1"); !errors.Is(err, ErrDocNotFound) {
		t.Fatalf("delete: %v", err)
	}
	if len(f.docs.deleted) != 0 || len(f.chunks.deletedDocs) != 0 {
		t.Fatal("nothing may be deleted on mismatch")
	}
	if _, err := os.Stat(f.docs.docs["d1"].FilePath); err != nil {
		t.Fatal("file must survive")
	}
	if f.chunks.listedChunks != 0 {
		t.Fatal("chunks must not be read for a foreign doc")
	}
	// the owner still works
	if _, err := f.svc.Get(ctx, "A", "d1"); err != nil {
		t.Fatalf("owner get: %v", err)
	}
	if _, _, err := f.svc.List(ctx, "A", "kbA", 1, 20); err != nil {
		t.Fatalf("owner list: %v", err)
	}
}

func TestModelHelpersSkippedWithoutModel(t *testing.T) {
	f := newDocFixture(t, true)
	ctx := context.Background()
	if f.svc.modelFor(ctx) != nil {
		t.Fatal("no clients: modelFor must be nil")
	}
	doc := mkDoc("d1", "A", "kbA", models.DocStatusProcessing)
	chunks := []*models.Chunk{{ID: "c1", Content: "hello", Metadata: "{}"}}
	saved := false
	if err := f.svc.enrichChunksWithQuestions(ctx, doc, chunks, func([]*models.Chunk) error { saved = true; return nil }); err != nil || saved {
		t.Fatalf("without a model nothing may be generated or saved: %v, saved=%v", err, saved)
	}
	f.svc.extractAndStoreEntities(ctx, doc, chunks)
	f.svc.processResumeDocument(ctx, doc, chunks)
	if chunks[0].Metadata != "{}" {
		t.Fatalf("metadata changed: %s", chunks[0].Metadata)
	}
}

func TestDelete_DecrementsDocCountOnlyWhenReady(t *testing.T) {
	statuses := []models.DocumentStatus{
		models.DocStatusPending, models.DocStatusProcessing, models.DocStatusReady,
		models.DocStatusFailed, models.DocStatusAwaitingKey,
	}
	for _, st := range statuses {
		f := newDocFixture(t, true, mkDoc("d1", "A", "kbA", st))
		if err := f.svc.Delete(context.Background(), "A", "d1"); err != nil {
			t.Fatalf("%s: %v", st, err)
		}
		want := 0
		if st == models.DocStatusReady {
			want = 1
		}
		if len(f.kbs.deltas) != want || (want == 1 && f.kbs.deltas[0] != -1) {
			t.Fatalf("%s: doc count deltas %v, want %d decrement(s)", st, f.kbs.deltas, want)
		}
	}
}
