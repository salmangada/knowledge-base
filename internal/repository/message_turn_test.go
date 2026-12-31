package repository

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

// addTurn saves a question and, unless answer is empty, its answer.
func addTurn(t *testing.T, repo MessageRepository, session, id, question, answer string) {
	t.Helper()
	ctx := context.Background()
	if err := repo.Create(ctx, &models.Message{ID: "q" + id, SessionID: session, Role: models.RoleUser, Content: question, References: "[]", Status: models.MessageComplete}); err != nil {
		t.Fatal(err)
	}
	if answer == "" {
		return
	}
	if err := repo.Create(ctx, &models.Message{ID: "a" + id, SessionID: session, Role: models.RoleAssistant, Content: answer, References: "[]", Status: models.MessageComplete, ReplyTo: "q" + id}); err != nil {
		t.Fatal(err)
	}
}

func contents(t *testing.T, repo MessageRepository, session string) []string {
	t.Helper()
	msgs, err := repo.GetRecentBySession(context.Background(), session, 50)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range msgs {
		out = append(out, m.Content)
	}
	return out
}

func newQuestion(session, id, text string) *models.Message {
	return &models.Message{ID: id, SessionID: session, Role: models.RoleUser, Content: text, References: "[]", Status: models.MessageComplete}
}

func TestMessage_ReplaceTurnSwapsTheLastQuestionAndItsAnswer(t *testing.T) {
	repo := NewMessageRepository(newTurnDB(t))
	addTurn(t, repo, "s1", "1", "first", "one")
	addTurn(t, repo, "s1", "2", "second", "bad answer")

	if err := repo.ReplaceTurn(context.Background(), "q2", newQuestion("s1", "q3", "second, better")); err != nil {
		t.Fatal(err)
	}
	if got := contents(t, repo, "s1"); len(got) != 3 || got[0] != "first" || got[1] != "one" || got[2] != "second, better" {
		t.Fatalf("messages = %q", got)
	}
}

func TestMessage_ReplaceTurnRefusesAnythingButTheLastQuestion(t *testing.T) {
	repo := NewMessageRepository(newTurnDB(t))
	addTurn(t, repo, "s1", "1", "first", "one")
	addTurn(t, repo, "s1", "2", "second", "two")
	addTurn(t, repo, "s2", "9", "other chat", "nine")

	for name, id := range map[string]string{"an earlier question": "q1", "an answer": "a2", "another chat's question": "q9", "unknown": "nope"} {
		if err := repo.ReplaceTurn(context.Background(), id, newQuestion("s1", "new", "x")); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
	if got := contents(t, repo, "s1"); len(got) != 4 {
		t.Fatalf("messages = %q, want the four untouched", got)
	}
	if got := contents(t, repo, "s2"); len(got) != 2 {
		t.Fatalf("other chat = %q", got)
	}
}

// A stopped answer is saved after the browser left. By then its question may
// already have been asked again.
func TestMessage_LateAnswerToAReplacedQuestionIsDropped(t *testing.T) {
	repo := NewMessageRepository(newTurnDB(t))
	ctx := context.Background()
	addTurn(t, repo, "s1", "1", "first", "")
	if err := repo.ReplaceTurn(ctx, "q1", newQuestion("s1", "q2", "again")); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, &models.Message{ID: "a1", SessionID: "s1", Role: models.RoleAssistant, Content: "late", References: "[]", Status: models.MessageStopped, ReplyTo: "q1"}); err != nil {
		t.Fatal(err)
	}
	if got := contents(t, repo, "s1"); len(got) != 1 || got[0] != "again" {
		t.Fatalf("messages = %q", got)
	}
}

// Chats from before answers were linked can be regenerated too.
func TestMessage_MigrationLinksOldAnswersToTheirQuestions(t *testing.T) {
	db := newTurnDB(t)
	for _, step := range []string{"down", "up"} {
		if step == "up" {
			if _, err := db.Exec(`
				INSERT INTO messages (id, session_id, role, content, created_at) VALUES
				('q1', 's1', 'user', 'first', now() - interval '4 min'), ('a1', 's1', 'assistant', 'one', now() - interval '3 min'),
				('q2', 's1', 'user', 'second', now() - interval '2 min'), ('a2', 's1', 'assistant', 'two', now() - interval '1 min'),
				('a0', 's2', 'assistant', 'no question', now())`); err != nil {
				t.Fatal(err)
			}
		}
		sql, err := os.ReadFile("../../migrations/000020_answer_feedback." + step + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(sql)); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}
	repo := NewMessageRepository(db)
	if err := repo.ReplaceTurn(context.Background(), "q2", newQuestion("s1", "q3", "again")); err != nil {
		t.Fatal(err)
	}
	if got := contents(t, repo, "s1"); len(got) != 3 || got[1] != "one" || got[2] != "again" {
		t.Fatalf("messages = %q", got)
	}
}

// newTurnDB has the chats s1 and s2 of user u1.
func newTurnDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db := newMigratedTestDB(t)
	addSession(t, db, "s1")
	addSession(t, db, "s2")
	return db
}
