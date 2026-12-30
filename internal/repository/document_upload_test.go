package repository

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
)

func hashedDoc(userID, kbID, hash string, size int64) *models.Document {
	d := newTestDoc(userID, kbID, models.DocStatusPending)
	d.ContentHash = hash
	d.FileSize = size
	return d
}

func TestCreateChecked_RejectsDuplicateInSameKB(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	first := hashedDoc("u1", "kb1", "h1", 10)
	if err := repo.CreateChecked(ctx, first, UploadLimits{}); err != nil {
		t.Fatal(err)
	}

	err := repo.CreateChecked(ctx, hashedDoc("u1", "kb1", "h1", 10), UploadLimits{})
	var dup *DuplicateError
	if !errors.As(err, &dup) {
		t.Fatalf("err = %v, want *DuplicateError", err)
	}
	if dup.Existing.ID != first.ID {
		t.Errorf("Existing = %s, want the first upload %s", dup.Existing.ID, first.ID)
	}

	// The same file in another knowledge base is allowed.
	if err := repo.CreateChecked(ctx, hashedDoc("u1", "kb2", "h1", 10), UploadLimits{}); err != nil {
		t.Errorf("same file in another KB: %v", err)
	}
	// Documents without a hash (uploaded before this feature) never collide.
	for i := 0; i < 2; i++ {
		if err := repo.CreateChecked(ctx, hashedDoc("u1", "kb1", "", 10), UploadLimits{}); err != nil {
			t.Errorf("unhashed document %d: %v", i, err)
		}
	}
}

// A failed copy is a duplicate too: the service resumes it rather than
// starting a new document, so nothing it finished is paid for again.
func TestCreateChecked_FailedCopyIsADuplicate(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	failed := hashedDoc("u1", "kb1", "h1", 10)
	failed.Status = models.DocStatusFailed
	if err := repo.Create(ctx, failed); err != nil {
		t.Fatal(err)
	}

	err := repo.CreateChecked(ctx, hashedDoc("u1", "kb1", "h1", 10), UploadLimits{MaxDocsPerKB: 1})
	var dup *DuplicateError
	if !errors.As(err, &dup) || dup.Existing.ID != failed.ID || dup.Existing.Status != models.DocStatusFailed {
		t.Fatalf("upload over a failed copy: %v, want a duplicate naming the failed document", err)
	}
	if _, err := repo.GetByID(ctx, failed.ID); err != nil {
		t.Errorf("the failed copy must stay: %v", err)
	}
}

func TestCreateChecked_EnforcesLimits(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	limits := UploadLimits{MaxDocsPerKB: 2, MaxBytesPerUser: 100}
	for i, size := range []int64{40, 40} {
		if err := repo.CreateChecked(ctx, hashedDoc("u1", "kb1", uuid.NewString(), size), limits); err != nil {
			t.Fatalf("upload %d: %v", i, err)
		}
	}
	if err := repo.CreateChecked(ctx, hashedDoc("u1", "kb1", uuid.NewString(), 1), limits); !errors.Is(err, ErrKBDocLimit) {
		t.Errorf("third document in kb1: err = %v, want ErrKBDocLimit", err)
	}
	// kb2 has room, but the user has only 20 bytes left.
	if err := repo.CreateChecked(ctx, hashedDoc("u1", "kb2", uuid.NewString(), 21), limits); !errors.Is(err, ErrUserStorageLimit) {
		t.Errorf("21 bytes over 80 used: err = %v, want ErrUserStorageLimit", err)
	}
	if err := repo.CreateChecked(ctx, hashedDoc("u1", "kb2", uuid.NewString(), 20), limits); err != nil {
		t.Errorf("exactly filling the limit: %v", err)
	}
	// Another user's usage is separate.
	if err := repo.CreateChecked(ctx, hashedDoc("u2", "kb3", uuid.NewString(), 100), limits); err != nil {
		t.Errorf("other user: %v", err)
	}
	// The quick pre-check agrees.
	if err := repo.CheckUploadLimits(ctx, "u1", "kb1", 1, limits); !errors.Is(err, ErrKBDocLimit) {
		t.Errorf("CheckUploadLimits = %v, want ErrKBDocLimit", err)
	}
}

func TestCreateChecked_ParallelUploadsOfSameFile(t *testing.T) {
	_, schema := newMigratedTestSchema(t)
	db := openInSchema(t, schema, 8)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = repo.CreateChecked(ctx, hashedDoc("u1", "kb1", "same", 10), UploadLimits{MaxDocsPerKB: 100})
		}(i)
	}
	wg.Wait()

	created, dups := 0, 0
	for _, err := range errs {
		var dup *DuplicateError
		switch {
		case err == nil:
			created++
		case errors.As(err, &dup):
			dups++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if created != 1 || dups != n-1 {
		t.Fatalf("created %d, duplicates %d; want exactly 1 and %d", created, dups, n-1)
	}
}

func TestFindReadyCopy(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	ready := hashedDoc("u1", "kb1", "h1", 10)
	ready.Status = models.DocStatusReady
	processing := hashedDoc("u1", "kb2", "h2", 10)
	processing.Status = models.DocStatusProcessing
	for _, d := range []*models.Document{ready, processing} {
		if err := repo.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
	}

	const model = "openai/m@4"
	if _, err := db.Exec(`UPDATE documents SET embedding_model = $1`, model); err != nil {
		t.Fatal(err)
	}

	got, err := repo.FindReadyCopy(ctx, "u1", "h1", "new-doc", model)
	if err != nil || got.ID != ready.ID {
		t.Fatalf("FindReadyCopy = %v, %v; want the ready document", got, err)
	}
	for name, args := range map[string][4]string{
		"other user":            {"u2", "h1", "new-doc", model},
		"excluded itself":       {"u1", "h1", ready.ID, model},
		"not ready":             {"u1", "h2", "new-doc", model},
		"no hash":               {"u1", "", "new-doc", model},
		"other embedding model": {"u1", "h1", "new-doc", "openai/other@4"},
		"unknown model":         {"u1", "h1", "new-doc", ""},
	} {
		if _, err := repo.FindReadyCopy(ctx, args[0], args[1], args[2], args[3]); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
}
