package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/graph"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// graphLLM plays the model: it "reads" lines such as "Asha Rao worked at
// Acme" from the document it is sent.
type graphLLM struct {
	mu     sync.Mutex
	calls  int
	models []string
	fail   func(call int, prompt string) error
}

func (g *graphLLM) Provider() llm.Provider { return llm.ProviderOpenAI }
func (g *graphLLM) ChatStream(context.Context, []llm.Message, llm.Options) (<-chan llm.StreamChunk, error) {
	return nil, errors.New("not used")
}
func (g *graphLLM) Chat(_ context.Context, m []llm.Message, o llm.Options) (string, error) {
	prompt := m[len(m)-1].Content
	g.mu.Lock()
	g.calls++
	call := g.calls
	g.models = append(g.models, o.Model)
	g.mu.Unlock()
	if g.fail != nil {
		if err := g.fail(call, prompt); err != nil {
			return "", err
		}
	}
	type obj = map[string]any
	var entities, facts []obj
	subject := ""
	for line := range strings.Lines(prompt) {
		number, line, _ := strings.Cut(strings.TrimSpace(line), "] ")
		for phrase, kind := range map[string][2]string{" worked at ": {"WORKED_AT", "company"}, " knows ": {"HAS_SKILL", "skill"}} {
			if a, b, ok := strings.Cut(line, phrase); ok {
				entities = append(entities, obj{"type": "person", "name": a}, obj{"type": kind[1], "name": b})
				subject = cmp.Or(subject, a)
				facts = append(facts, obj{"from": a, "type": kind[0], "to": b, "line": strings.TrimPrefix(number, "[")})
			}
		}
	}
	out, _ := json.Marshal(obj{"subject": subject, "entities": entities, "facts": facts})
	return string(out), nil
}

// sectionFixture is a Graph section with one queued file.
type sectionFixture struct {
	*controlsFixture
	store *graph.Store
	model *graphLLM
	sec   graph.Section
}

func newSectionFixture(t *testing.T, chunks []string, adjust func(*config.Config)) *sectionFixture {
	t.Helper()
	f := &sectionFixture{controlsFixture: newControlsFixture(t, 1, nil, adjust), model: &graphLLM{}}
	f.parser.batches, f.parser.total = [][]string{chunks}, int32(len(chunks))
	f.store = graph.NewStore(f.db)
	tpl, _ := graph.TemplateByID("resume")
	f.sec = graph.Section{ID: uuid.NewString(), UserID: "A", Name: "Resumes", Template: tpl.ID, Schema: tpl.Schema, LinkAcross: true}
	if err := f.store.CreateSection(context.Background(), f.sec); err != nil {
		t.Fatal(err)
	}
	f.kbID = f.sec.ID
	if _, err := f.db.Exec(`UPDATE documents SET knowledge_base_id = $1 WHERE id = $2`, f.sec.ID, f.doc.ID); err != nil {
		t.Fatal(err)
	}
	f.svc.SetGraph(graph.NewBuilder(f.store, nil, f.cfg.Graph.ConfirmCalls))
	f.svc.keys = fakeUserKeys{ready: Readiness{Embedding: true, Model: true}}
	f.svc.base[llm.ProviderOpenAI] = f.model
	return f
}

func (f *sectionFixture) names(typ string) []string {
	f.t.Helper()
	rows, _, err := f.store.ListEntities(context.Background(), []string{f.sec.ID}, graph.EntityFilter{Type: typ, Limit: 50})
	if err != nil {
		f.t.Fatal(err)
	}
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Name)
	}
	slices.Sort(out)
	return out
}

func (f *sectionFixture) steps() string {
	var steps []models.IngestStep
	if err := json.Unmarshal(f.get().IngestTrace, &steps); err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, s := range steps {
		out = append(out, s.Stage+":"+s.Status)
	}
	return strings.Join(out, " ")
}

func (f *sectionFixture) ready() {
	f.t.Helper()
	if d := f.get(); d.Status != models.DocStatusReady {
		f.t.Fatalf("status %s, stage %q: %s", d.Status, d.Stage, d.ErrorMessage)
	}
}

const ashaText = "Asha Rao worked at Acme\nAsha Rao worked at Globex\nAsha Rao knows Kafka"

func TestGraphIngest_ResumeToEntities(t *testing.T) {
	f := newSectionFixture(t, []string{ashaText}, nil)
	f.run()
	f.ready()
	if got := f.steps(); got != "parse:ok embed:ok extract:ok connect:ok finalize:ok" {
		t.Fatalf("steps: %s", got)
	}
	if f.model.calls != 1 {
		t.Fatalf("one model call is enough, made %d", f.model.calls)
	}
	if p, c, s := f.names("person"), f.names("company"), f.names("skill"); !slices.Equal(p, []string{"Asha Rao"}) ||
		!slices.Equal(c, []string{"Acme", "Globex"}) || !slices.Equal(s, []string{"Kafka"}) {
		t.Fatalf("people %v, companies %v, skills %v", p, c, s)
	}
	rows, _, _ := f.store.ListEntities(context.Background(), []string{f.sec.ID}, graph.EntityFilter{Type: "company", Name: "acme", Limit: 1})
	page, err := f.store.Entity(context.Background(), rows[0].ID, []string{f.sec.ID})
	if err != nil {
		t.Fatal(err)
	}
	source := page.Groups[0].Items[0].Sources[0]
	if source.Quote != "Asha Rao worked at Acme" || source.DocumentID != f.doc.ID {
		t.Fatalf("source %+v", source)
	}
	// The passage behind the sentence can be opened.
	chunks, err := f.chunks.ListByDocumentID(context.Background(), f.doc.ID)
	if err != nil || len(chunks) != 1 || chunks[0].ID != source.ChunkID {
		t.Fatalf("chunks %v, %v", chunks, err)
	}
}

// Three parts of about 3,000 tokens: one fails, and only it is read again.
func TestGraphIngest_RetryPaysOnlyForWhatIsMissing(t *testing.T) {
	filler := strings.Repeat("nothing to see in this line of the text\n", 260)
	f := newSectionFixture(t, []string{ashaText + "\n" + filler, filler + "Asha Rao knows Go", filler + "Asha Rao knows Rust"}, nil)
	var failures atomic.Int32
	f.model.fail = func(_ int, prompt string) error {
		if strings.Contains(prompt, "knows Rust") && failures.Add(1) == 1 {
			return errors.New("connection reset by peer")
		}
		return nil
	}
	f.run()
	if d := f.get(); d.Status != models.DocStatusPending || d.Stage != models.StageEmbedded {
		t.Fatalf("after the failure: %s %q %s", d.Status, d.Stage, d.ErrorMessage)
	}
	first := f.model.calls
	if first > 3 {
		t.Fatalf("%d calls", first)
	}
	f.db.MustExec(`UPDATE documents SET next_attempt_at = NULL`)
	f.run()
	f.ready()
	// Whatever finished before the failure is not read again.
	if saved := f.model.calls - first; saved != 4-first || f.parser.calls != 1 {
		t.Fatalf("calls %d then %d, parsed %d times", first, f.model.calls, f.parser.calls)
	}
	if got := f.names("skill"); !slices.Equal(got, []string{"Go", "Kafka", "Rust"}) {
		t.Fatalf("skills %v", got)
	}
}

func TestGraphIngest_WithoutAModelItWaits(t *testing.T) {
	f := newSectionFixture(t, []string{ashaText}, nil)
	delete(f.svc.base, llm.ProviderOpenAI)
	f.run()
	d := f.get()
	if d.Status != models.DocStatusAwaitingKey || !strings.Contains(d.ErrorMessage, "Add a model key in Settings") {
		t.Fatalf("%s: %s", d.Status, d.ErrorMessage)
	}
	f.svc.base[llm.ProviderOpenAI] = f.model
	if _, err := f.svc.Process(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	f.run()
	f.ready()
}

func TestGraphIngest_CostGuard(t *testing.T) {
	filler := strings.Repeat("nothing to see in this line of the text\n", 260)
	f := newSectionFixture(t, []string{ashaText + filler, filler, filler}, func(c *config.Config) { c.Graph.ConfirmCalls = 2 })
	f.run()
	d := f.get()
	if d.Status != models.DocStatusPaused || !strings.Contains(d.ErrorMessage, "about 3 model calls") || f.model.calls != 0 {
		t.Fatalf("%s: %s (%d calls)", d.Status, d.ErrorMessage, f.model.calls)
	}
	if _, err := f.svc.Process(context.Background(), "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	f.run()
	f.ready()
}

// Only an answer to the estimate approves the cost: not adding the missing
// key, and not resuming what the owner paused by hand.
func TestGraphIngest_CostIsAskedAfterOtherPauses(t *testing.T) {
	filler := strings.Repeat("nothing to see in this line of the text\n", 260)
	f := newSectionFixture(t, []string{ashaText + filler, filler, filler}, func(c *config.Config) { c.Graph.ConfirmCalls = 2 })
	ctx := context.Background()
	asked := func(when string) {
		t.Helper()
		f.run()
		if d := f.get(); d.Status != models.DocStatusPaused || !strings.Contains(d.ErrorMessage, "about 3 model calls") || f.model.calls != 0 {
			t.Fatalf("%s: %s: %s (%d calls)", when, d.Status, d.ErrorMessage, f.model.calls)
		}
	}
	if _, err := f.svc.Pause(ctx, "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Process(ctx, "A", f.doc.ID); err != nil {
		t.Fatal(err)
	}
	delete(f.svc.base, llm.ProviderOpenAI)
	f.run()
	if d := f.get(); d.Status != models.DocStatusAwaitingKey || d.Stage != models.StageEmbedded {
		t.Fatalf("%s %q", d.Status, d.Stage)
	}
	f.svc.base[llm.ProviderOpenAI] = f.model
	if n, err := f.svc.ProcessPending(ctx, "A", f.sec.ID); err != nil || n != 1 {
		t.Fatalf("started %d, %v", n, err)
	}
	asked("after adding the key")
	if f.parser.calls != 1 {
		t.Fatalf("parsed %d times", f.parser.calls)
	}
}

func TestGraphIngest_UsesTheChosenModel(t *testing.T) {
	f := newSectionFixture(t, []string{ashaText}, nil)
	f.svc.keys = withPreferences{fakeUserKeys{ready: Readiness{Embedding: true, Model: true}}, llm.Preferences{DefaultProvider: "openai", DefaultModel: "chosen-model"}}
	f.run()
	f.ready()
	if !slices.Equal(f.model.models, []string{"chosen-model"}) {
		t.Fatalf("models %q", f.model.models)
	}
}

type withPreferences struct {
	fakeUserKeys
	prefs llm.Preferences
}

func (k withPreferences) WithUserKeys(ctx context.Context, userID string) (context.Context, error) {
	ctx, err := k.fakeUserKeys.WithUserKeys(ctx, userID)
	return llm.WithPreferences(ctx, k.prefs), err
}

// Starting over, reading again and deleting, with an answer of the user.
func TestGraphIngest_StartOverKeepsAnswersAndDeleteRemovesAll(t *testing.T) {
	ctx := context.Background()
	f := newSectionFixture(t, []string{ashaText}, nil)
	f.run()
	f.ready()

	// A second resume of someone with the same name.
	f.parser.batches, f.parser.total = [][]string{{"Asha Rao worked at Initech"}}, 1
	second := *f.doc
	second.ID, second.Title, second.Status = uuid.NewString(), "Second", models.DocStatusPending
	if err := f.docs.Create(ctx, &second); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.q.DeleteByDocumentID(ctx, 4, second.ID) })
	f.db.MustExec(`UPDATE documents SET knowledge_base_id = $1 WHERE id = $2`, f.sec.ID, second.ID)
	f.run()
	reviews, err := f.store.Reviews(ctx, []string{f.sec.ID}, "")
	if err != nil || len(reviews) != 1 {
		t.Fatalf("reviews %+v, %v", reviews, err)
	}
	if err := f.store.Answer(ctx, reviews[0].ID, []string{f.sec.ID}, graph.AnswerSame); err != nil {
		t.Fatal(err)
	}

	f.doc.ID = second.ID
	if _, err := f.svc.StartOver(ctx, "A", second.ID); err != nil {
		t.Fatal(err)
	}
	calls := f.model.calls
	f.run()
	f.ready()
	if f.model.calls != calls+1 {
		t.Fatal("start over must read the file anew")
	}
	if got := f.names("person"); len(got) != 1 {
		t.Fatalf("the answer was lost: %v", got)
	}

	if err := f.svc.Delete(ctx, "A", second.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.names("company"); !slices.Equal(got, []string{"Acme", "Globex"}) {
		t.Fatalf("companies after delete: %v", got)
	}
	if err := f.svc.DeleteSection(ctx, "B", f.sec.ID); !errors.Is(err, ErrKBNotFound) {
		t.Fatalf("someone else's section: %v", err)
	}
	if err := f.svc.DeleteSection(ctx, "A", f.sec.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"graph_entities", "graph_mentions", "graph_facts", "graph_windows", "graph_entity_keys", "graph_match_reviews", "chunks"} {
		var n int
		if err := f.db.Get(&n, `SELECT count(*) FROM `+table); err != nil || n != 0 {
			t.Errorf("%s: %d rows left, %v", table, n, err)
		}
	}
}

func TestGraphIngest_ReadAgainAfterNewTypes(t *testing.T) {
	ctx := context.Background()
	f := newSectionFixture(t, []string{ashaText}, nil)
	f.run()
	f.ready()
	schema := f.sec.Schema
	delete(schema.RelationTypes, "HAS_SKILL")
	delete(schema.EntityTypes, "skill")
	if err := f.store.UpdateSchema(ctx, f.sec.ID, schema); err != nil {
		t.Fatal(err)
	}
	ids, err := f.store.OutdatedDocuments(ctx, f.sec.ID)
	if err != nil || len(ids) != 1 {
		t.Fatalf("outdated %v, %v", ids, err)
	}
	n, err := f.svc.ReadAgain(ctx, "A", f.sec.ID, ids)
	if err != nil || n != 1 {
		t.Fatalf("started %d, %v", n, err)
	}
	f.run()
	f.ready()
	if got := f.names("skill"); len(got) != 0 || f.parser.calls != 1 {
		t.Fatalf("skills %v, parsed %d times", got, f.parser.calls)
	}
	if ids, _ := f.store.OutdatedDocuments(ctx, f.sec.ID); len(ids) != 0 {
		t.Fatalf("still outdated: %v", ids)
	}
	if _, err := f.svc.Resummarize(ctx, "A", f.doc.ID); err == nil {
		t.Fatal("files in Graph have no summary")
	}
}

// A file deleted while the model reads it leaves nothing behind.
func TestGraphIngest_DeletedWhileReading(t *testing.T) {
	f := newSectionFixture(t, []string{ashaText}, nil)
	f.model.fail = func(int, string) error {
		return f.svc.Delete(context.Background(), "A", f.doc.ID)
	}
	f.run()
	for _, table := range []string{"graph_entities", "graph_mentions", "graph_windows", "chunks"} {
		var n int
		if err := f.db.Get(&n, `SELECT count(*) FROM `+table); err != nil || n != 0 {
			t.Errorf("%s: %d rows left, %v", table, n, err)
		}
	}
}

func TestSectionFiles_OwnerAndLimits(t *testing.T) {
	ctx := context.Background()
	f := newSectionFixture(t, []string{ashaText}, func(c *config.Config) { c.Storage.MaxDocsPerKB, c.Storage.MaxDocsPerSection = 1, 2 })
	doc, err := f.svc.AddTextToSection(ctx, "A", f.sec.ID, "Notes: on  Ben", "Ben Cole worked at Acme")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Notes: on Ben" || doc.FileType != "txt" || doc.Status != models.DocStatusPending {
		t.Fatalf("doc %+v", doc)
	}
	var dup *DuplicateDocumentError
	f.db.MustExec(`UPDATE documents SET status = 'ready' WHERE id = $1`, doc.ID)
	if _, err := f.svc.AddTextToSection(ctx, "A", f.sec.ID, "Again", "Something else"); !errors.Is(err, ErrInvalidUpload) || !strings.Contains(err.Error(), "section already has the maximum of 2") {
		t.Fatalf("limit: %v", err)
	}
	f.cfg.Storage.MaxDocsPerSection = 0
	if _, err := f.svc.AddTextToSection(ctx, "A", f.sec.ID, "Again", "Ben Cole worked at Acme"); !errors.As(err, &dup) || !strings.Contains(err.Error(), "in this section") {
		t.Fatalf("duplicate: %v", err)
	}
	for name, err := range map[string]error{
		"another user":     second(f.svc.AddTextToSection(ctx, "B", f.sec.ID, "x", "y")),
		"no title":         second(f.svc.AddTextToSection(ctx, "A", f.sec.ID, " ", "y")),
		"the KB route":     second(f.svc.Upload(ctx, "A", f.sec.ID, nil, nil)),
		"the KB list":      third(f.svc.List(ctx, "A", f.sec.ID, 1, 10)),
		"the KB delete":    f.svc.DeleteKnowledgeBase(ctx, "A", f.sec.ID),
		"another's list":   third(f.svc.ListSectionFiles(ctx, "B", f.sec.ID, 1, 10)),
		"re-read by other": second(f.svc.ReadAgain(ctx, "B", f.sec.ID, nil)),
	} {
		if !errors.Is(err, ErrKBNotFound) && !errors.Is(err, ErrInvalidUpload) {
			t.Errorf("%s: %v", name, err)
		}
	}
	docs, total, err := f.svc.ListSectionFiles(ctx, "A", f.sec.ID, 1, 10)
	if err != nil || total != 2 || len(docs) != 2 {
		t.Fatalf("files %d of %d, %v", len(docs), total, err)
	}
}

func second[T any](_ T, err error) error        { return err }
func third[T, U any](_ T, _ U, err error) error { return err }

// The queue itself, with two workers, ends with one shared company.
func TestGraphIngest_WorkersShareEntities(t *testing.T) {
	ctx := context.Background()
	f := newSectionFixture(t, []string{"Ben Cole worked at Acme"}, nil)
	f.svc.Delete(ctx, "A", f.doc.ID)
	var ids []string
	for i := range 6 {
		doc, err := f.svc.AddTextToSection(ctx, "A", f.sec.ID, fmt.Sprint("f", i), fmt.Sprint("text ", i))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, doc.ID)
		t.Cleanup(func() { _ = f.q.DeleteByDocumentID(ctx, 4, doc.ID) })
	}
	stop := f.svc.StartIngest(IngestOptions{Workers: 3, Lease: time.Minute, Poll: 20 * time.Millisecond})
	defer stop()
	waitFor(t, 30*time.Second, func() bool {
		var n int
		_ = f.db.Get(&n, `SELECT count(*) FROM documents WHERE status = 'ready' AND id = ANY($1)`, pq.Array(ids))
		return n == len(ids)
	})
	if got := f.names("company"); !slices.Equal(got, []string{"Acme"}) {
		t.Fatalf("companies %v", got)
	}
	if got := f.names("person"); len(got) != 6 {
		t.Fatalf("six files name a Ben Cole without an address; nobody is joined: %v", got)
	}
}

func waitFor(t *testing.T, limit time.Duration, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !cond(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
	}
}
