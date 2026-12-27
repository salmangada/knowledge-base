package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
)

func (r *fakeDocRepo) ListAllByKnowledgeBase(_ context.Context, kbID string) ([]*models.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*models.Document
	for _, d := range r.docs {
		if d.KnowledgeBaseID == kbID {
			c := *d
			out = append(out, &c)
		}
	}
	return out, nil
}

// ListInDeletedKnowledgeBases: documents still stored whose knowledge base
// is in deletedKBs.
func (r *fakeDocRepo) ListInDeletedKnowledgeBases(_ context.Context, limit int) ([]*models.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*models.Document
	for _, d := range r.docs {
		if r.deletedKBs[d.KnowledgeBaseID] && len(out) < limit {
			c := *d
			out = append(out, &c)
		}
	}
	return out, nil
}

func (r *fakeKBRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deletedIDs = append(r.deletedIDs, id)
	delete(r.kbs, id)
	return nil
}

// storedDoc gives a document a real file in dir, so its removal can be seen.
func storedDoc(t *testing.T, dir, id, user, kb string, st models.DocumentStatus) *models.Document {
	t.Helper()
	d := mkDoc(id, user, kb, st)
	d.FilePath = filepath.Join(dir, id+".txt")
	if err := os.WriteFile(d.FilePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDeleteKnowledgeBase_RemovesEveryDocumentAndItsData(t *testing.T) {
	dir := t.TempDir()
	docs := []*models.Document{
		storedDoc(t, dir, "ready", "A", "kbA", models.DocStatusReady),
		storedDoc(t, dir, "queued", "A", "kbA", models.DocStatusPending),
		storedDoc(t, dir, "running", "A", "kbA", models.DocStatusProcessing),
		storedDoc(t, dir, "broken", "A", "kbA", models.DocStatusFailed),
		storedDoc(t, dir, "other", "A", "kbA2", models.DocStatusReady),
	}
	f := newDocFixture(t, true, docs...)

	if err := f.svc.DeleteKnowledgeBase(context.Background(), "A", "kbA"); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(f.kbs.deletedIDs, []string{"kbA"}) {
		t.Fatalf("deleted knowledge bases %v, want [kbA]", f.kbs.deletedIDs)
	}
	gone := []string{"ready", "queued", "running", "broken"}
	for _, id := range gone {
		if !slices.Contains(f.docs.deleted, id) {
			t.Errorf("document %s not deleted (deleted: %v)", id, f.docs.deleted)
		}
		if !slices.Contains(f.chunks.deletedDocs, id) {
			t.Errorf("chunks of %s not deleted", id)
		}
		if _, err := os.Stat(filepath.Join(dir, id+".txt")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("file of %s still there (err=%v)", id, err)
		}
	}
	if slices.Contains(f.docs.deleted, "other") {
		t.Fatal("a document of another knowledge base was deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "other.txt")); err != nil {
		t.Fatalf("file of another knowledge base removed: %v", err)
	}
	// The knowledge base is gone, so its count is not adjusted per document.
	if len(f.kbs.deltas) != 0 {
		t.Fatalf("doc count changed: %v", f.kbs.deltas)
	}
}

func TestDeleteKnowledgeBase_OnlyTheOwner(t *testing.T) {
	f := newDocFixture(t, true, mkDoc("d1", "A", "kbA", models.DocStatusReady))
	if err := f.svc.DeleteKnowledgeBase(context.Background(), "B", "kbA"); !errors.Is(err, ErrKBNotFound) {
		t.Fatalf("err = %v, want ErrKBNotFound", err)
	}
	if len(f.kbs.deletedIDs) != 0 || len(f.docs.deleted) != 0 || len(f.chunks.deletedDocs) != 0 {
		t.Fatal("another user's delete must change nothing")
	}
}

func TestPurgeDeletedKnowledgeBases_RemovesLeftovers(t *testing.T) {
	dir := t.TempDir()
	f := newDocFixture(t, true,
		storedDoc(t, dir, "left1", "A", "gone", models.DocStatusReady),
		storedDoc(t, dir, "left2", "B", "gone", models.DocStatusPending),
		storedDoc(t, dir, "live", "A", "kbA", models.DocStatusReady),
	)
	f.docs.deletedKBs = map[string]bool{"gone": true}

	n, err := f.svc.PurgeDeletedKnowledgeBases(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("removed %d (err=%v), want 2", n, err)
	}
	slices.Sort(f.docs.deleted)
	if !slices.Equal(f.docs.deleted, []string{"left1", "left2"}) {
		t.Fatalf("deleted %v, want [left1 left2]", f.docs.deleted)
	}
	if _, err := os.Stat(filepath.Join(dir, "live.txt")); err != nil {
		t.Fatalf("live document's file removed: %v", err)
	}
	// Nothing left: a second run removes nothing.
	if n, err := f.svc.PurgeDeletedKnowledgeBases(context.Background()); err != nil || n != 0 {
		t.Fatalf("second run removed %d (err=%v)", n, err)
	}
}

// stuckDocs always reports the same leftover, as if its chunks would not go.
type stuckDocs struct{ *fakeDocRepo }

func (r stuckDocs) ListInDeletedKnowledgeBases(context.Context, int) ([]*models.Document, error) {
	return []*models.Document{mkDoc("stuck", "A", "gone", models.DocStatusReady)}, nil
}

func TestPurgeDeletedKnowledgeBases_DoesNotLoopOnALeftoverThatStays(t *testing.T) {
	f := newDocFixture(t, true)
	f.svc.docRepo = stuckDocs{f.docs}
	n, err := f.svc.PurgeDeletedKnowledgeBases(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("removed %d (err=%v), want one attempt", n, err)
	}
}
