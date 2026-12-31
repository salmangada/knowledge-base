package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

// newFeedbackDB has u1's chat s1 with one answer, "a1", from the document d1
// of knowledge base kb1.
func newFeedbackDB(t *testing.T) (*sqlx.DB, FeedbackRepository, MessageRepository) {
	t.Helper()
	db := newTurnDB(t)
	if _, err := db.Exec(`
		INSERT INTO knowledge_bases (id, user_id, name) VALUES ('kb1', 'u1', 'Handbook');
		INSERT INTO documents (id, knowledge_base_id, user_id, title, file_name, file_type, file_size) VALUES ('d1', 'kb1', 'u1', 'Kafka.pdf', 'Kafka.pdf', 'pdf', 1)`); err != nil {
		t.Fatal(err)
	}
	messages := NewMessageRepository(db)
	addTurn(t, messages, "s1", "1", "How long are messages kept?", "Two days [1].")
	if _, err := db.Exec(`UPDATE messages SET "references" = '[{"document_id":"d1","document_title":"Kafka.pdf"},{"document_id":"d1"},{"document_id":""}]' WHERE id = 'a1'`); err != nil {
		t.Fatal(err)
	}
	return db, NewFeedbackRepository(db), messages
}

func toReview(t *testing.T, repo FeedbackRepository, user string) []*models.Feedback {
	t.Helper()
	list, err := repo.ListToReview(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestFeedback_ShownOnTheAnswerAndChangeable(t *testing.T) {
	_, repo, messages := newFeedbackDB(t)
	ctx := context.Background()
	rated := func() *models.Message {
		msgs, err := messages.GetRecentBySession(ctx, "s1", 10)
		if err != nil {
			t.Fatal(err)
		}
		return msgs[1]
	}
	if m := rated(); m.Rating != "" {
		t.Fatalf("rating before any = %q", m.Rating)
	}
	if err := repo.Save(ctx, "u1", "a1", models.RatingDown, "It is seven days"); err != nil {
		t.Fatal(err)
	}
	if m := rated(); m.Rating != models.RatingDown {
		t.Fatalf("rating = %q", m.Rating)
	}
	if err := repo.Save(ctx, "u1", "a1", models.RatingUp, ""); err != nil {
		t.Fatal(err)
	}
	if m := rated(); m.Rating != models.RatingUp {
		t.Fatalf("rating after the change = %q", m.Rating)
	}
	if n := len(toReview(t, repo, "u1")); n != 0 {
		t.Fatalf("%d answers to review, want none after thumbs up", n)
	}
	if err := repo.Delete(ctx, "u1", "a1"); err != nil {
		t.Fatal(err)
	}
	if m := rated(); m.Rating != "" {
		t.Fatalf("rating after taking it back = %q", m.Rating)
	}
}

func TestFeedback_ToReviewHasWhatIsNeededToJudgeTheAnswer(t *testing.T) {
	_, repo, _ := newFeedbackDB(t)
	if err := repo.Save(context.Background(), "u1", "a1", models.RatingDown, "It is seven days"); err != nil {
		t.Fatal(err)
	}
	list := toReview(t, repo, "u1")
	if len(list) != 1 {
		t.Fatalf("%d to review", len(list))
	}
	f := list[0]
	if f.MessageID != "a1" || f.Question != "How long are messages kept?" || f.Answer != "Two days [1]." || f.Reason != "It is seven days" {
		t.Fatalf("feedback = %+v", f)
	}
	if len(f.KnowledgeBaseIDs) != 1 || f.KnowledgeBaseIDs[0] != "kb1" {
		t.Fatalf("knowledge bases = %q", f.KnowledgeBaseIDs)
	}
}

// Thumbs down and then "try again" is the usual order.
func TestFeedback_SurvivesTheAnswerBeingReplaced(t *testing.T) {
	_, repo, messages := newFeedbackDB(t)
	ctx := context.Background()
	if err := repo.Save(ctx, "u1", "a1", models.RatingDown, ""); err != nil {
		t.Fatal(err)
	}
	if err := messages.ReplaceTurn(ctx, "q1", newQuestion("s1", "q2", "again")); err != nil {
		t.Fatal(err)
	}
	if list := toReview(t, repo, "u1"); len(list) != 1 || list[0].Question != "How long are messages kept?" {
		t.Fatalf("to review = %+v", list)
	}
}

func TestFeedback_GoesWithTheDeletedChat(t *testing.T) {
	_, repo, messages := newFeedbackDB(t)
	ctx := context.Background()
	if err := repo.Save(ctx, "u1", "a1", models.RatingDown, ""); err != nil {
		t.Fatal(err)
	}
	if err := messages.DeleteBySessionID(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	if n := len(toReview(t, repo, "u1")); n != 0 {
		t.Fatalf("%d left of a deleted chat", n)
	}
}

func TestFeedback_OnlyOnOwnAnswers(t *testing.T) {
	db, repo, _ := newFeedbackDB(t)
	ctx := context.Background()
	for name, c := range map[string]struct{ user, message string }{
		"another user's answer": {"u2", "a1"},
		"a question":            {"u1", "q1"},
		"unknown":               {"u1", "nope"},
	} {
		if err := repo.Save(ctx, c.user, c.message, models.RatingDown, ""); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
	if err := repo.Save(ctx, "u1", "a1", models.RatingDown, ""); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, "u2", "a1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting another user's: err = %v", err)
	}
	if n := len(toReview(t, repo, "u2")); n != 0 {
		t.Errorf("another user sees %d", n)
	}
	if err := NewSessionRepository(db).Delete(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(ctx, "u1", "a1", models.RatingUp, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("an answer of a deleted chat: err = %v", err)
	}
}

func TestGolden_AddedFromFeedback(t *testing.T) {
	_, repo, messages := newFeedbackDB(t)
	ctx := context.Background()
	if err := repo.Save(ctx, "u1", "a1", models.RatingDown, ""); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddGolden(ctx, &models.GoldenQuestion{ID: "g0", UserID: "u2", Query: "x", Evidence: []string{"y"}}, "a1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("from another user's feedback: err = %v", err)
	}
	if err := repo.AddGolden(ctx, &models.GoldenQuestion{ID: "g1", UserID: "u1", Query: "How long does Kafka keep messages?", Evidence: []string{"seven days", "168 hours"}}, "a1"); err != nil {
		t.Fatal(err)
	}
	if n := len(toReview(t, repo, "u1")); n != 0 {
		t.Fatalf("%d still to review", n)
	}
	// The golden question is the user's own and outlives the chat.
	if err := messages.DeleteBySessionID(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	golden, err := repo.ListGolden(ctx, "u1")
	if err != nil || len(golden) != 1 {
		t.Fatalf("%d golden questions, err %v", len(golden), err)
	}
	g := golden[0]
	if g.Query != "How long does Kafka keep messages?" || len(g.Evidence) != 2 || g.Evidence[1] != "168 hours" || len(g.KnowledgeBaseIDs) != 1 || g.KnowledgeBaseIDs[0] != "kb1" {
		t.Fatalf("golden = %+v", g)
	}
	if other, _ := repo.ListGolden(ctx, "u2"); len(other) != 0 {
		t.Fatal("another user sees the golden question")
	}
	if err := repo.DeleteGolden(ctx, "u2", "g1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting another user's: err = %v", err)
	}
	if err := repo.DeleteGolden(ctx, "u1", "g1"); err != nil {
		t.Fatal(err)
	}
}
