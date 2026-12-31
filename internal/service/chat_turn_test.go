package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
)

// ReplaceTurn drops the last turn of the history, like the database.
func (m *planMessages) ReplaceTurn(ctx context.Context, questionID string, msg *models.Message) error {
	for i := len(m.history) - 1; i >= 0; i-- {
		if m.history[i].Role != models.RoleUser {
			continue
		}
		if m.history[i].ID != questionID {
			break
		}
		m.history = m.history[:i]
		return m.Create(ctx, msg)
	}
	return repository.ErrNotFound
}

func savedTurns(pairs ...string) []*models.Message {
	var out []*models.Message
	for i := 0; i+1 < len(pairs); i += 2 {
		id := string(rune('1' + i/2))
		out = append(out,
			&models.Message{ID: "q" + id, Role: models.RoleUser, Content: pairs[i], References: "[]", Status: models.MessageComplete},
			&models.Message{ID: "a" + id, Role: models.RoleAssistant, Content: pairs[i+1], References: "[]", Status: models.MessageComplete, ReplyTo: "q" + id})
	}
	return out
}

// replace asks query in place of the question with the given id and returns
// the events in order.
func (f *outcomeFixture) replace(query, questionID string) ([]event.Event, error) {
	var events []event.Event
	bus := event.NewEventBus()
	for _, typ := range []event.EventType{event.EventTurn, event.EventThinking, event.EventReferences, event.EventChatStream} {
		bus.On(typ, func(_ context.Context, e event.Event) error {
			events = append(events, e)
			return nil
		})
	}
	req := &ChatRequest{SessionID: "s1", Query: query, KnowledgeBaseIDs: []string{"kb1"}, Provider: "openai", Replace: questionID}
	return events, f.svc.StreamChat(context.Background(), req, "u1", bus)
}

// The browser needs the ids even when the answer is stopped or fails, so they
// come before anything else.
func TestStreamChat_SendsTheSavedIDsFirst(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	events, err := f.replace("How long are messages kept?", "")
	if err != nil {
		t.Fatal(err)
	}
	turn, ok := events[0].Data.(event.TurnData)
	if !ok {
		t.Fatalf("first event = %+v", events[0])
	}
	answer := f.savedAnswer(t, "How long are messages kept?")
	question := f.msgs.saved[0]
	if turn.QuestionID != question.ID || turn.AnswerID != answer.ID || answer.ID == "" {
		t.Fatalf("turn = %+v, saved %q and %q", turn, question.ID, answer.ID)
	}
	if answer.ReplyTo != question.ID {
		t.Fatalf("answer replies to %q", answer.ReplyTo)
	}
}

func TestStreamChat_AskingAgainForgetsTheReplacedAnswer(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	f.msgs.history = savedTurns("What is Kafka?", "A log [1].", "How long are messages kept?", "WRONG two days [1].")
	if _, err := f.replace("How long are messages kept?", "q2"); err != nil {
		t.Fatal(err)
	}
	f.savedAnswer(t, "How long are messages kept?")
	var prompt strings.Builder
	for _, m := range f.model.answered[0] {
		prompt.WriteString(m.Content + "\n")
	}
	if strings.Contains(prompt.String(), "WRONG") {
		t.Fatal("the model still reads the replaced answer")
	}
	if !strings.Contains(prompt.String(), "What is Kafka?") {
		t.Fatal("the earlier turn is missing from the history")
	}
}

func TestStreamChat_ReplacingAQuestionThatIsNotTheLastIsRefused(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	f.msgs.history = savedTurns("What is Kafka?", "A log [1].", "How long?", "Seven days [1].")
	if _, err := f.replace("What is Kafka?", "q1"); !errors.Is(err, ErrNotLastQuestion) {
		t.Fatalf("err = %v, want ErrNotLastQuestion", err)
	}
	if len(f.msgs.saved) != 0 || len(f.model.answered) != 0 {
		t.Fatalf("%d messages saved, %d answers written", len(f.msgs.saved), len(f.model.answered))
	}
}

func TestStreamChat_EditingTheFirstQuestionRenamesTheChat(t *testing.T) {
	for title, want := range map[string]string{
		"How long?":    "How long are messages kept?",
		"My own title": "My own title",
	} {
		f := newOutcomeFixture(t, http.StatusOK)
		f.sessions.session.Title = title
		f.msgs.history = savedTurns("How long?", "How long is what?")
		if _, err := f.replace("How long are messages kept?", "q1"); err != nil {
			t.Fatal(err)
		}
		if got := f.sessions.session.Title; got != want {
			t.Errorf("title %q became %q, want %q", title, got, want)
		}
	}
}
