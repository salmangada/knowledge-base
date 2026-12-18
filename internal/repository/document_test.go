package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/migrations"
)

// newDocTestDB connects to TEST_DATABASE_URL, creates a throwaway schema and
// applies migration 000001 inside it. It skips when the variable is unset.
func newDocTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := sqlx.Connect("postgres", url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	schema := "doctest_" + hex.EncodeToString(b)
	if _, err := db.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DROP SCHEMA IF EXISTS ` + schema + ` CASCADE`)
		db.Close()
	})
	if _, err := db.Exec(`SET search_path TO ` + schema + `, public`); err != nil {
		t.Fatalf("set search_path: %v", err)
	}
	sqlBytes, err := migrations.UpFS.ReadFile("000001_init.up.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	if _, err := db.Exec(string(sqlBytes)); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	return db
}

func newTestDoc(userID, kbID string, status models.DocumentStatus) *models.Document {
	return &models.Document{
		ID: uuid.NewString(), KnowledgeBaseID: kbID, UserID: userID,
		Title: "t", FileName: "t.txt", FileType: "txt", FileSize: 1, Status: status,
	}
}

func TestRecoverOnStartup_MarksPendingAndProcessing(t *testing.T) {
	db := newDocTestDB(t)
	repo := NewDocumentRepository(db)
	ctx := context.Background()

	docs := map[models.DocumentStatus]*models.Document{}
	for _, st := range []models.DocumentStatus{
		models.DocStatusPending, models.DocStatusProcessing, models.DocStatusReady,
		models.DocStatusFailed, models.DocStatusAwaitingKey,
	} {
		d := newTestDoc("u1", "kb1", st)
		if err := repo.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
		docs[st] = d
	}

	n, err := repo.MarkInterrupted(ctx)
	if err != nil || n != 2 {
		t.Fatalf("MarkInterrupted = %d, %v; want 2", n, err)
	}
	want := map[models.DocumentStatus]models.DocumentStatus{
		models.DocStatusPending:     models.DocStatusFailed,
		models.DocStatusProcessing:  models.DocStatusFailed,
		models.DocStatusReady:       models.DocStatusReady,
		models.DocStatusFailed:      models.DocStatusFailed,
		models.DocStatusAwaitingKey: models.DocStatusAwaitingKey,
	}
	for st, d := range docs {
		got, err := repo.GetByID(ctx, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != want[st] {
			t.Errorf("%s -> %s, want %s", st, got.Status, want[st])
		}
	}
	got, _ := repo.GetByID(ctx, docs[models.DocStatusPending].ID)
	if got.ErrorMessage != "Interrupted by a server restart" {
		t.Errorf("message = %q", got.ErrorMessage)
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
