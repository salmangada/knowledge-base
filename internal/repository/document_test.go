package repository

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

// newDocTestDB is a throwaway schema with every migration applied; it skips
// when TEST_DATABASE_URL is unset.
func newDocTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	return newMigratedTestDB(t)
}

func newTestDoc(userID, kbID string, status models.DocumentStatus) *models.Document {
	return &models.Document{
		ID: uuid.NewString(), KnowledgeBaseID: kbID, UserID: userID,
		Title: "t", FileName: "t.txt", FileType: "txt", FileSize: 1, Status: status,
	}
}

func TestSetStatusIf_AndListByUserAndStatus(t *testing.T) {
	db := newDocTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	a := newTestDoc("u1", "kb1", models.DocStatusAwaitingKey)
	b := newTestDoc("u1", "kb2", models.DocStatusAwaitingKey)
	c := newTestDoc("u2", "kb1", models.DocStatusAwaitingKey)
	for _, d := range []*models.Document{a, b, c} {
		if err := repo.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
	}

	all, err := repo.ListByUserAndStatus(ctx, "u1", "", models.DocStatusAwaitingKey)
	if err != nil || len(all) != 2 {
		t.Fatalf("all kbs: %d, %v", len(all), err)
	}
	one, err := repo.ListByUserAndStatus(ctx, "u1", "kb1", models.DocStatusAwaitingKey)
	if err != nil || len(one) != 1 || one[0].ID != a.ID {
		t.Fatalf("scoped: %v, %v", one, err)
	}

	from := []models.DocumentStatus{models.DocStatusAwaitingKey, models.DocStatusFailed}
	ok, err := repo.SetStatusIf(ctx, a.ID, from, models.DocStatusPending)
	if err != nil || !ok {
		t.Fatalf("first SetStatusIf = %v, %v", ok, err)
	}
	ok, err = repo.SetStatusIf(ctx, a.ID, from, models.DocStatusPending)
	if err != nil || ok {
		t.Fatalf("second SetStatusIf = %v, %v; want false", ok, err)
	}
}
