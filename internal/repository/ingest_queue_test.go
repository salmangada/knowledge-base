package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

const testLease = time.Minute

func createDocs(t *testing.T, repo DocumentRepository, docs ...*models.Document) {
	t.Helper()
	for _, d := range docs {
		if err := repo.Create(context.Background(), d); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // distinct created_at, so claim order is defined
	}
}

func claim(t *testing.T, repo DocumentRepository, maxPerUser int) *models.Document {
	t.Helper()
	d, err := repo.ClaimNext(context.Background(), testLease, maxPerUser)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestClaimNext_TakesOnlyDueDocumentsOldestFirst(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	first := newTestDoc("u1", "kb1", models.DocStatusPending)
	second := newTestDoc("u1", "kb1", models.DocStatusPending)
	deleted := newTestDoc("u1", "kb1", models.DocStatusPending)
	var skipped []*models.Document
	for _, st := range []models.DocumentStatus{models.DocStatusReady, models.DocStatusFailed, models.DocStatusAwaitingKey} {
		skipped = append(skipped, newTestDoc("u1", "kb1", st))
	}
	createDocs(t, repo, append([]*models.Document{deleted, first, second}, skipped...)...)
	if err := repo.Delete(ctx, deleted.ID); err != nil {
		t.Fatal(err)
	}

	got := claim(t, repo, 0)
	if got == nil || got.ID != first.ID {
		t.Fatalf("claimed %v, want the oldest pending document", got)
	}
	if got.Status != models.DocStatusProcessing || got.Attempts != 1 || got.LeaseToken == "" || !got.LockedUntil.Valid {
		t.Errorf("claimed doc = status %s, attempts %d, token %q, locked %v", got.Status, got.Attempts, got.LeaseToken, got.LockedUntil)
	}
	if got := claim(t, repo, 0); got == nil || got.ID != second.ID {
		t.Fatalf("second claim = %v, want the next pending document", got)
	}
	if got := claim(t, repo, 0); got != nil {
		t.Fatalf("claimed %s (%s); ready, failed, awaiting_key, deleted and leased documents must be skipped", got.ID, got.Status)
	}
}

func TestLeaseGuardsEveryWorkerWrite(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()
	kbID := newTestKB(t, db)

	d := newTestDoc("u1", kbID, models.DocStatusPending)
	createDocs(t, repo, d)
	got := claim(t, repo, 0)

	if err := repo.SetStage(ctx, d.ID, "wrong-token", models.StageParsed); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("SetStage with a stale token: %v, want ErrLeaseLost", err)
	}
	if err := repo.SetStage(ctx, d.ID, got.LeaseToken, models.StageParsed); err != nil {
		t.Fatal(err)
	}
	if ok, err := repo.RenewLease(ctx, d.ID, got.LeaseToken, testLease); !ok || err != nil {
		t.Fatalf("RenewLease = %v, %v", ok, err)
	}
	if err := repo.CompleteIngest(ctx, d.ID, got.LeaseToken, 7, ""); err != nil {
		t.Fatal(err)
	}
	ready, _ := repo.GetByID(ctx, d.ID)
	if ready.Status != models.DocStatusReady || ready.ChunkCount != 7 || ready.Stage != models.StageParsed || ready.LeaseToken != "" {
		t.Errorf("after complete: %+v", ready)
	}
	var count int
	if err := db.Get(&count, `SELECT doc_count FROM knowledge_bases WHERE id = $1`, kbID); err != nil || count != 1 {
		t.Errorf("KB doc_count = %d, %v; want 1", count, err)
	}
	// A second completion (a duplicate worker) changes nothing.
	if err := repo.CompleteIngest(ctx, d.ID, got.LeaseToken, 7, ""); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("second complete: %v, want ErrLeaseLost", err)
	}
	if err := db.Get(&count, `SELECT doc_count FROM knowledge_bases WHERE id = $1`, kbID); err != nil || count != 1 {
		t.Errorf("KB doc_count after duplicate = %d, want 1", count)
	}

	// Deleting a document mid-processing ends the lease.
	d2 := newTestDoc("u1", kbID, models.DocStatusPending)
	createDocs(t, repo, d2)
	c2 := claim(t, repo, 0)
	if err := repo.Delete(ctx, d2.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := repo.RenewLease(ctx, d2.ID, c2.LeaseToken, testLease); ok {
		t.Error("lease renewed on a deleted document")
	}
}

func TestExpiredLeaseIsTakenOverAndOldOwnerLocked(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	d := newTestDoc("u1", "kb1", models.DocStatusPending)
	createDocs(t, repo, d)
	crashed, err := repo.ClaimNext(ctx, time.Millisecond, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetStage(ctx, d.ID, crashed.LeaseToken, models.StageParsed); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // the worker "crashed"; its lease runs out

	takeover := claim(t, repo, 0)
	if takeover == nil || takeover.ID != d.ID {
		t.Fatalf("expired lease not taken over: %v", takeover)
	}
	if takeover.Attempts != 2 || takeover.Stage != models.StageParsed {
		t.Errorf("takeover: attempts %d, stage %q; want 2 and the saved stage", takeover.Attempts, takeover.Stage)
	}
	if err := repo.SetStage(ctx, d.ID, crashed.LeaseToken, models.StageEmbedded); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("old owner's write: %v, want ErrLeaseLost", err)
	}
}

func TestRetryReleaseAndFail(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	d := newTestDoc("u1", "kb1", models.DocStatusPending)
	createDocs(t, repo, d)

	c := claim(t, repo, 0)
	if err := repo.RetryIngest(ctx, d.ID, c.LeaseToken, time.Hour, "Retrying: docreader unavailable"); err != nil {
		t.Fatal(err)
	}
	if got := claim(t, repo, 0); got != nil {
		t.Fatal("a document in backoff must not be claimed")
	}
	waiting, _ := repo.GetByID(ctx, d.ID)
	if waiting.Status != models.DocStatusPending || waiting.ErrorMessage != "Retrying: docreader unavailable" {
		t.Errorf("after retry: %s %q", waiting.Status, waiting.ErrorMessage)
	}

	// Make it due again, claim, then release (shutdown): attempts go back.
	if _, err := db.Exec(`UPDATE documents SET next_attempt_at = now() WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}
	c = claim(t, repo, 0)
	if c == nil || c.Attempts != 2 {
		t.Fatalf("claim after backoff = %v", c)
	}
	if err := repo.ReleaseIngest(ctx, d.ID, c.LeaseToken); err != nil {
		t.Fatal(err)
	}
	c = claim(t, repo, 0)
	if c == nil || c.Attempts != 2 {
		t.Fatalf("released document must be claimable at once without counting the attempt, got %v", c)
	}
	if err := repo.FailIngest(ctx, d.ID, c.LeaseToken, "Unsupported file type"); err != nil {
		t.Fatal(err)
	}
	failed, _ := repo.GetByID(ctx, d.ID)
	if failed.Status != models.DocStatusFailed || failed.ErrorMessage != "Unsupported file type" {
		t.Errorf("after fail: %s %q", failed.Status, failed.ErrorMessage)
	}

	// Process (SetStatusIf) restarts it from scratch.
	if ok, err := repo.SetStatusIf(ctx, d.ID, []models.DocumentStatus{models.DocStatusFailed}, models.DocStatusPending); !ok || err != nil {
		t.Fatal(ok, err)
	}
	restarted := claim(t, repo, 0)
	if restarted == nil || restarted.Attempts != 1 || restarted.Stage != models.StageNone {
		t.Errorf("restarted = %+v; want attempts 1 and no stage", restarted)
	}
	if n, err := repo.CountQueued(ctx); err != nil || n != 1 {
		t.Errorf("CountQueued = %d, %v", n, err)
	}
}

func TestClaimNext_PerUserCapLetsOtherUsersThrough(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewDocumentRepository(db)

	a1 := newTestDoc("heavy", "kb1", models.DocStatusPending)
	a2 := newTestDoc("heavy", "kb1", models.DocStatusPending)
	b1 := newTestDoc("light", "kb2", models.DocStatusPending)
	createDocs(t, repo, a1, a2, b1)

	if got := claim(t, repo, 1); got == nil || got.ID != a1.ID {
		t.Fatalf("first claim = %v", got)
	}
	if got := claim(t, repo, 1); got == nil || got.ID != b1.ID {
		t.Fatalf("second claim = %v; want the other user's document while 'heavy' is at its cap", got)
	}
	if got := claim(t, repo, 1); got != nil {
		t.Fatalf("third claim = %s; 'heavy' is still at its cap", got.ID)
	}
}

func TestClaimNext_ParallelWorkersClaimEachDocumentOnce(t *testing.T) {
	_, schema := newMigratedTestSchema(t)
	db := openInSchema(t, schema, 8)
	repo := NewDocumentRepository(db)

	const docs = 20
	for i := 0; i < docs; i++ {
		if err := repo.Create(context.Background(), newTestDoc("u1", "kb1", models.DocStatusPending)); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				d, err := repo.ClaimNext(context.Background(), testLease, 0)
				if errors.Is(err, ErrNotFound) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				seen[d.ID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(seen) != docs {
		t.Fatalf("claimed %d distinct documents, want %d", len(seen), docs)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("document %s claimed %d times", id, n)
		}
	}
}

func TestChunkEmbeddingProgressAndMetadata(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewChunkRepository(db)
	ctx := context.Background()

	var chunks []*models.Chunk
	for i := 0; i < 5; i++ {
		chunks = append(chunks, &models.Chunk{ID: uuid.NewString(), DocumentID: "d1", KnowledgeBaseID: "kb1", Content: "c", ChunkIndex: i, Metadata: "{}"})
	}
	copied := &models.Chunk{ID: uuid.NewString(), DocumentID: "d2", KnowledgeBaseID: "kb1", Content: "c", Metadata: "{}", Embedded: true}
	if err := repo.BatchCreate(ctx, append(chunks, copied)); err != nil {
		t.Fatal(err)
	}

	todo, err := repo.ListUnembedded(ctx, "d1", 3)
	if err != nil || len(todo) != 3 || todo[0].ChunkIndex != 0 || todo[2].ChunkIndex != 2 {
		t.Fatalf("first page = %d chunks, %v", len(todo), err)
	}
	if err := repo.MarkEmbedded(ctx, []string{todo[0].ID, todo[1].ID, todo[2].ID}); err != nil {
		t.Fatal(err)
	}
	todo, _ = repo.ListUnembedded(ctx, "d1", 3)
	if len(todo) != 2 || todo[0].ChunkIndex != 3 {
		t.Fatalf("after marking, %d left starting at %d; want 2 starting at 3", len(todo), todo[0].ChunkIndex)
	}
	if rest, _ := repo.ListUnembedded(ctx, "d2", 10); len(rest) != 0 {
		t.Error("a chunk inserted as embedded is listed as unembedded")
	}

	chunks[0].Metadata = `{"questions":["why?"]}`
	chunks[1].Metadata = `{"page":2}`
	if err := repo.UpdateMetadata(ctx, chunks[:2]); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.GetByID(ctx, chunks[0].ID)
	if got.Metadata != `{"questions": ["why?"]}` {
		t.Errorf("metadata = %s", got.Metadata)
	}
}

// newTestKB inserts a knowledge base row and returns its ID.
func newTestKB(t *testing.T, db *sqlx.DB) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO knowledge_bases (id, user_id, name) VALUES ($1, 'u1', 'kb')`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestChunkListWindows(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewChunkRepository(db)
	ctx := context.Background()

	ids := map[string]string{} // "doc/index" -> id
	var chunks []*models.Chunk
	for _, doc := range []string{"d1", "d2"} {
		for i := 0; i < 8; i++ {
			id := uuid.NewString()
			ids[fmt.Sprintf("%s/%d", doc, i)] = id
			chunks = append(chunks, &models.Chunk{ID: id, DocumentID: doc, KnowledgeBaseID: "kb1", Content: fmt.Sprintf("%s-%d", doc, i), ChunkIndex: i, Metadata: "{}"})
		}
	}
	if err := repo.BatchCreate(ctx, chunks); err != nil {
		t.Fatal(err)
	}

	// d1/2 and d1/3 overlap (0..5), d2/7 is at the end, plus an unknown ID.
	got, err := repo.ListWindows(ctx, []string{ids["d1/2"], ids["d1/3"], ids["d2/7"], uuid.NewString()}, 2)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, c := range got {
		seen = append(seen, c.Content)
	}
	want := "d1-0 d1-1 d1-2 d1-3 d1-4 d1-5 d2-5 d2-6 d2-7"
	if strings.Join(seen, " ") != want {
		t.Fatalf("windows = %v\nwant      %s (each chunk once, ordered, within the document)", seen, want)
	}

	if none, err := repo.ListWindows(ctx, nil, 2); err != nil || len(none) != 0 {
		t.Fatalf("no IDs = %d chunks, %v", len(none), err)
	}

	// Only in this test's schema: others are dropped by tests that run at the same time.
	var exists bool
	if err := db.GetContext(ctx, &exists, `SELECT to_regclass('idx_chunks_doc_chunk_index') IS NOT NULL`); err != nil || !exists {
		t.Fatalf("index from migration 000010 is missing: %v", err)
	}
}
