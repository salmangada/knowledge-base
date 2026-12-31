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
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// streamLLM streams chunks as the answer; onStart runs when the stream opens.
type streamLLM struct {
	scriptedLLM
	chunks  []llm.StreamChunk
	onStart func()
}

func (f *streamLLM) ChatStream(_ context.Context, msgs []llm.Message, _ llm.Options) (<-chan llm.StreamChunk, error) {
	f.answered = append(f.answered, msgs)
	if f.onStart != nil {
		f.onStart()
	}
	ch := make(chan llm.StreamChunk, len(f.chunks))
	for _, c := range f.chunks {
		ch <- c
	}
	close(ch)
	return ch, nil
}

type namedKBs struct {
	repository.KnowledgeBaseRepository
}

func (namedKBs) GetByID(_ context.Context, id string) (*models.KnowledgeBase, error) {
	return &models.KnowledgeBase{ID: id, Name: "Handbook", Type: "general"}, nil
}

// titledSessions holds one session and refuses a cancelled context.
type titledSessions struct {
	repository.SessionRepository
	session models.Session
}

func (s *titledSessions) GetByID(ctx context.Context, _ string) (*models.Session, error) {
	copied := s.session
	return &copied, ctx.Err()
}

func (s *titledSessions) Update(ctx context.Context, sess *models.Session) error {
	s.session = *sess
	return ctx.Err()
}

// liveMessages is planMessages that refuses a cancelled context, as the
// database does.
type liveMessages struct{ planMessages }

func (m *liveMessages) Create(ctx context.Context, msg *models.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.planMessages.Create(ctx, msg)
}

// outcomeFixture is a chat over a knowledge base "Handbook" with one document
// "Kafka.pdf" whose only chunk is about retention.
type outcomeFixture struct {
	svc      *ChatService
	model    *streamLLM
	msgs     *liveMessages
	sessions *titledSessions
	index    *fakeIndex
	repo     *corpus
	reply    strings.Builder
}

func newOutcomeFixture(t *testing.T, embedStatus int) *outcomeFixture {
	t.Helper()
	chunk := &models.Chunk{ID: "kafka-0", DocumentID: "kafka", KnowledgeBaseID: "kb1", Content: "Kafka keeps messages for seven days."}
	f := &outcomeFixture{
		model:    &streamLLM{chunks: []llm.StreamChunk{{Content: "Seven days [1]."}, {Done: true}}},
		msgs:     &liveMessages{},
		sessions: &titledSessions{},
		index:    &fakeIndex{hits: []string{"kafka-0"}},
		repo:     &corpus{windowRepo: windowRepo{chunks: []*models.Chunk{chunk}}},
	}
	search := searchOver(t, f.index, f.repo, embedStatus)
	docs := &planDocs{docs: []*models.Document{{ID: "kafka", KnowledgeBaseID: "kb1", UserID: "u1", Title: "Kafka.pdf", Status: models.DocStatusReady}}}
	f.svc = NewChatService(search, nil, map[llm.Provider]llm.Client{llm.ProviderOpenAI: f.model},
		f.msgs, f.sessions, f.repo, docs, namedKBs{}, nil, search.config)
	return f
}

func (f *outcomeFixture) ask(ctx context.Context, query string) error {
	bus := event.NewEventBus()
	bus.On(event.EventChatStream, func(_ context.Context, e event.Event) error {
		d := e.Data.(event.StreamData)
		if d.Reset {
			f.reply.Reset()
		}
		f.reply.WriteString(d.Content)
		return nil
	})
	return f.svc.StreamChat(ctx, &ChatRequest{SessionID: "s1", Query: query, KnowledgeBaseIDs: []string{"kb1"}, Provider: "openai"}, "u1", bus)
}

// savedAnswer checks the question was saved once and returns the answer.
func (f *outcomeFixture) savedAnswer(t *testing.T, question string) *models.Message {
	t.Helper()
	if len(f.msgs.saved) != 2 {
		t.Fatalf("%d messages saved, want the question and the answer", len(f.msgs.saved))
	}
	if q := f.msgs.saved[0]; q.Role != models.RoleUser || q.Content != question || q.Status != models.MessageComplete {
		t.Fatalf("saved question = %+v", q)
	}
	return f.msgs.saved[1]
}

// ---------- what is saved ----------

func TestStreamChat_FinishedAnswerIsSavedComplete(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	if err := f.ask(context.Background(), "How long are messages kept?"); err != nil {
		t.Fatal(err)
	}
	a := f.savedAnswer(t, "How long are messages kept?")
	if a.Status != models.MessageComplete || a.Content != "Seven days [1]." || !strings.Contains(a.References, "kafka-0") {
		t.Fatalf("saved answer = %+v", a)
	}
}

func TestStreamChat_QuestionIsSavedBeforeTheAnswerStarts(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	saved := 0
	f.model.onStart = func() { saved = len(f.msgs.saved) }
	if err := f.ask(context.Background(), "How long are messages kept?"); err != nil {
		t.Fatal(err)
	}
	if saved != 1 || f.sessions.session.Title != "How long are messages kept?" {
		t.Fatalf("saved %d messages, title %q when the answer started", saved, f.sessions.session.Title)
	}
}

func TestStreamChat_ProviderErrorKeepsThePartialAnswer(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	f.model.chunks = []llm.StreamChunk{{Content: "Seven"}, {Error: errors.New("provider down"), Done: true}}
	if err := f.ask(context.Background(), "How long?"); err == nil || err.Error() != "provider down" {
		t.Fatalf("err = %v, want the provider's message without a prefix", err)
	}
	a := f.savedAnswer(t, "How long?")
	if a.Status != models.MessageFailed || a.Content != "Seven" || !strings.Contains(a.References, "kafka-0") {
		t.Fatalf("saved answer = %+v", a)
	}
}

func TestStreamChat_StopKeepsThePartialAnswer(t *testing.T) {
	// Some providers report the cancelled request, others just end the stream.
	for name, end := range map[string][]llm.StreamChunk{
		"error":  {{Content: "Seven"}, {Error: context.Canceled, Done: true}},
		"silent": {{Content: "Seven"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOutcomeFixture(t, http.StatusOK)
			ctx, cancel := context.WithCancel(context.Background())
			f.model.chunks, f.model.onStart = end, cancel
			if err := f.ask(ctx, "How long?"); !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want canceled", err)
			}
			if a := f.savedAnswer(t, "How long?"); a.Status != models.MessageStopped || a.Content != "Seven" || !strings.Contains(a.References, "kafka-0") {
				t.Fatalf("saved answer = %+v", a)
			}
		})
	}
}

func TestStreamChat_FailureBeforeAnyTextCitesNothing(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	f.model.chunks = []llm.StreamChunk{{Error: errors.New("provider down"), Done: true}}
	_ = f.ask(context.Background(), "How long?")
	if a := f.savedAnswer(t, "How long?"); a.Status != models.MessageFailed || a.Content != "" || a.References != "[]" {
		t.Fatalf("saved answer = %+v", a)
	}
}

// ---------- failed and empty searches ----------

func TestStreamChat_FailedSearchIsAnErrorNotAnAnswer(t *testing.T) {
	cases := map[string]struct {
		embedStatus int
		indexErr    error
		want        string
	}{
		"key rejected": {http.StatusUnauthorized, nil, "Couldn't search your knowledge base: your embedding key was rejected. Check it in Settings."},
		"index down":   {http.StatusOK, errors.New("dial tcp 10.0.0.5: refused"), "Couldn't search your knowledge base. Please try again."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOutcomeFixture(t, c.embedStatus)
			f.index.err = c.indexErr
			if err := f.ask(context.Background(), "How long are messages kept?"); err == nil || err.Error() != c.want {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if len(f.model.answered) != 0 {
				t.Fatal("the model must not answer without the sources")
			}
			if a := f.savedAnswer(t, "How long are messages kept?"); a.Status != models.MessageFailed {
				t.Fatalf("saved answer = %+v", a)
			}
		})
	}
}

func TestStreamChat_NothingFoundSaysSoWithoutTheModel(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	f.index.hits = nil
	if err := f.ask(context.Background(), "What is the parental leave policy?"); err != nil {
		t.Fatal(err)
	}
	if len(f.model.answered) != 0 {
		t.Fatal("the model must not answer from its own knowledge")
	}
	reply := f.reply.String()
	if !strings.Contains(reply, "couldn't find anything about that in **Handbook**") || !strings.Contains(reply, ":::followups\n- Summarize Kafka.pdf") {
		t.Fatalf("reply = %q", reply)
	}
	if a := f.savedAnswer(t, "What is the parental leave policy?"); a.Status != models.MessageComplete || a.Content != reply {
		t.Fatalf("saved answer = %+v", a)
	}
}

func TestStreamChat_NoReadyDocumentsSaysSo(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	f.index.hits = nil
	f.svc.docRepo = &planDocs{}
	if err := f.ask(context.Background(), "What is the leave policy?"); err != nil {
		t.Fatal(err)
	}
	if reply := f.reply.String(); !strings.Contains(reply, "**Handbook** has no documents ready to search yet") || strings.Contains(reply, FollowupsMarker) {
		t.Fatalf("reply = %q", reply)
	}
}

func TestStreamChat_SmallTalkStillGetsAReply(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	f.index.hits = nil
	if err := f.ask(context.Background(), "Hello!"); err != nil {
		t.Fatal(err)
	}
	if len(f.model.answered) != 1 {
		t.Fatal("a greeting needs no sources: the model should reply")
	}
}

func TestIsSmallTalk(t *testing.T) {
	for _, q := range []string{"hi", "Hello there!", "ok, thanks!", "Thank you so much.", "Good morning", "great, got it", "what can you do?"} {
		if !isSmallTalk(q) {
			t.Errorf("%q is small talk", q)
		}
	}
	for _, q := range []string{"history of Kafka", "hi, what is the refund policy?", "thanks giving menu", "ok to deploy on Friday?", ""} {
		if isSmallTalk(q) {
			t.Errorf("%q is a question for the documents", q)
		}
	}
}

func TestHybridSearch_FailureOnlyMattersWhenNothingWasFound(t *testing.T) {
	chunk := &models.Chunk{ID: "a-0", DocumentID: "a", Content: "text"}
	repo := &corpus{windowRepo: windowRepo{chunks: []*models.Chunk{chunk}}, keywordErr: errors.New("db busy")}

	found, err := searchOver(t, &fakeIndex{hits: []string{"a-0"}}, repo, http.StatusOK).HybridSearch(context.Background(), "q", []string{"kb"}, 5)
	if err != nil || len(found) != 1 {
		t.Fatalf("one working source is enough: %d results, err %v", len(found), err)
	}
	_, err = searchOver(t, &fakeIndex{}, repo, http.StatusOK).HybridSearch(context.Background(), "q", []string{"kb"}, 5)
	if !errors.Is(err, ErrSearchUnavailable) {
		t.Fatalf("err = %v, want ErrSearchUnavailable: a failed search must not look empty", err)
	}
	_, err = searchOver(t, &fakeIndex{}, &corpus{}, http.StatusOK).HybridSearch(context.Background(), "q", []string{"kb"}, 5)
	if err != nil {
		t.Fatalf("finding nothing is not an error: %v", err)
	}
}

var _ vectorIndex = (*vectorstore.QdrantStore)(nil)
