package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/migrations"
)

// newResearchTestDB connects to TEST_DATABASE_URL, creates a throwaway schema,
// applies migration 000007 inside it and drops the schema on cleanup. Nothing
// is ever created in the public schema.
func newResearchTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := sqlx.Connect("postgres", url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// One connection so the session-level search_path applies to every query.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	schema := "drtest_" + hex.EncodeToString(b)
	if _, err := db.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DROP SCHEMA IF EXISTS ` + schema + ` CASCADE`)
		db.Close()
	})
	if _, err := db.Exec(`SET search_path TO ` + schema); err != nil {
		t.Fatalf("set search_path: %v", err)
	}
	sqlBytes, err := migrations.UpFS.ReadFile("000007_add_research_reports.up.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	if _, err := db.Exec(string(sqlBytes)); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	return db
}

func newTestReport(userID string) *models.ResearchReport {
	return &models.ResearchReport{
		ID: uuid.NewString(), UserID: userID, Query: "what is a test query",
		Preset: "quick", SourcesMode: "web", KBIDs: "[]",
		SearchProvider: "brave", LLMProvider: "openai", LLMModel: "gpt-x",
	}
}

func TestResearchReportRepo_Lifecycle(t *testing.T) {
	db := newResearchTestDB(t)
	repo := NewResearchReportRepository(db)
	ctx := context.Background()
	user := uuid.NewString()

	rep := newTestReport(user)
	if err := repo.Create(ctx, rep); err != nil {
		t.Fatal(err)
	}
	if rep.CreatedAt.IsZero() || rep.UpdatedAt.IsZero() {
		t.Fatal("Create did not fill timestamps")
	}
	got, err := repo.GetByID(ctx, rep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "queued" || got.Outline != "" || got.CompletedAt != nil {
		t.Fatalf("unexpected initial row: %+v", got)
	}
	if _, err := repo.GetByID(ctx, uuid.NewString()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}

	if err := repo.SaveOutline(ctx, rep.ID, "A Title", `{"sections":[]}`); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetStatus(ctx, rep.ID, "running", ""); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.GetByID(ctx, rep.ID)
	if got.Status != "running" || got.Title != "A Title" || got.Outline == "" || got.CompletedAt != nil {
		t.Fatalf("after outline/running: %+v", got)
	}

	if err := repo.SaveResult(ctx, rep.ID, "Final", "# Report", `[{"n":1}]`, `{"words":2}`); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.GetByID(ctx, rep.ID)
	if got.Status != "completed" || got.CompletedAt == nil || got.ReportMD != "# Report" || got.Title != "Final" {
		t.Fatalf("after result: %+v", got)
	}

	list, err := repo.ListByUserID(ctx, user, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %d", err, len(list))
	}
	if list[0].ReportMD != "" {
		t.Fatal("ListByUserID must leave ReportMD empty")
	}

	// failed sets completed_at and error
	r2 := newTestReport(user)
	if err := repo.Create(ctx, r2); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetStatus(ctx, r2.ID, "failed", "boom"); err != nil {
		t.Fatal(err)
	}
	g2, _ := repo.GetByID(ctx, r2.ID)
	if g2.Status != "failed" || g2.Error != "boom" || g2.CompletedAt == nil {
		t.Fatalf("failed row: %+v", g2)
	}
	list, _ = repo.ListByUserID(ctx, user, 10)
	if len(list) != 2 || list[0].ID != r2.ID {
		t.Fatal("expected newest first")
	}
	list, _ = repo.ListByUserID(ctx, user, 1)
	if len(list) != 1 {
		t.Fatal("limit not applied")
	}
}

func TestResearchReportRepo_Events(t *testing.T) {
	db := newResearchTestDB(t)
	repo := NewResearchReportRepository(db)
	ctx := context.Background()

	rep := newTestReport(uuid.NewString())
	if err := repo.Create(ctx, rep); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if err := repo.AppendEvent(ctx, &models.ResearchEvent{ReportID: rep.ID, Seq: i, Type: "x", Data: `{"i":1}`}); err != nil {
			t.Fatal(err)
		}
	}
	evs, err := repo.EventsAfter(ctx, rep.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Seq != 2 || evs[1].Seq != 3 {
		t.Fatalf("events: %+v", evs)
	}
	if err := repo.Delete(ctx, rep.ID); err != nil {
		t.Fatal(err)
	}
	evs, _ = repo.EventsAfter(ctx, rep.ID, 0)
	if len(evs) != 0 {
		t.Fatal("events should cascade on delete")
	}
	if _, err := repo.GetByID(ctx, rep.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("report should be gone")
	}
}

func TestResearchReportRepo_MarkInterrupted(t *testing.T) {
	db := newResearchTestDB(t)
	repo := NewResearchReportRepository(db)
	ctx := context.Background()
	user := uuid.NewString()

	mk := func(status string) *models.ResearchReport {
		r := newTestReport(user)
		if err := repo.Create(ctx, r); err != nil {
			t.Fatal(err)
		}
		if status != "queued" {
			if err := repo.SetStatus(ctx, r.ID, status, ""); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	q, run, done := mk("queued"), mk("running"), mk("completed")

	n, err := repo.MarkInterrupted(ctx)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	for _, id := range []string{q.ID, run.ID} {
		g, _ := repo.GetByID(ctx, id)
		if g.Status != "failed" || g.Error != "Interrupted by a server restart" || g.CompletedAt == nil {
			t.Fatalf("not interrupted: %+v", g)
		}
	}
	g, _ := repo.GetByID(ctx, done.ID)
	if g.Status != "completed" || g.Error != "" {
		t.Fatalf("completed row touched: %+v", g)
	}
}
