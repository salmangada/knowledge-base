package repository

import (
	"context"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

func addSession(t *testing.T, db *sqlx.DB, id string) {
	t.Helper()
	if err := NewSessionRepository(db).Create(context.Background(), &models.Session{ID: id, UserID: "u1", Title: "chat"}); err != nil {
		t.Fatal(err)
	}
}

func TestMessage_StatusRoundTrip(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewMessageRepository(db)
	ctx := context.Background()
	addSession(t, db, "s1")
	// A message saved before the column existed counts as complete.
	if _, err := db.Exec(`INSERT INTO messages (id, session_id, role, content) VALUES ('m0', 's1', 'user', 'old')`); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, &models.Message{ID: "m1", SessionID: "s1", Role: models.RoleAssistant, Content: "part", References: "[]", Status: models.MessageStopped}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetRecentBySession(ctx, "s1", 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("%d messages, err %v", len(got), err)
	}
	if got[0].Status != models.MessageComplete || got[1].Status != models.MessageStopped {
		t.Fatalf("statuses = %q, %q", got[0].Status, got[1].Status)
	}
}

// An answer that was still streaming when its chat was deleted must not come
// back into the table.
func TestMessage_NotSavedIntoADeletedSession(t *testing.T) {
	db := newMigratedTestDB(t)
	ctx := context.Background()
	addSession(t, db, "s1")
	if err := NewSessionRepository(db).Delete(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	if err := NewMessageRepository(db).Create(ctx, &models.Message{ID: "m1", SessionID: "s1", Role: models.RoleAssistant, Content: "late", References: "[]", Status: models.MessageStopped}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.Get(&n, `SELECT COUNT(*) FROM messages`); err != nil || n != 0 {
		t.Fatalf("%d messages left in a deleted chat, err %v", n, err)
	}
}
