package deepresearch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

// svcRepo adds report storage to memRepo.
type svcRepo struct {
	*memRepo
	reports map[string]*models.ResearchReport
}

func newSvcRepo() *svcRepo {
	return &svcRepo{memRepo: newMemRepo(), reports: map[string]*models.ResearchReport{}}
}

func (r *svcRepo) Create(_ context.Context, rep *models.ResearchReport) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	rep.CreatedAt, rep.UpdatedAt = now, now
	cp := *rep
	r.reports[rep.ID] = &cp
	return nil
}
func (r *svcRepo) GetByID(_ context.Context, id string) (*models.ResearchReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rep, ok := r.reports[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	cp := *rep
	return &cp, nil
}
func (r *svcRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.reports, id)
	return nil
}
func (r *svcRepo) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reports)
}

type fakeSettings struct{ providers []string }

func (f fakeSettings) PersonalProviders(context.Context, string) ([]string, error) {
	return f.providers, nil
}

type ownerKBs struct{ owner map[string]string }

func (f ownerKBs) GetByID(_ context.Context, id string) (*models.KnowledgeBase, error) {
	o, ok := f.owner[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	return &models.KnowledgeBase{ID: id, UserID: o}, nil
}

type stubSearch struct{}

func (stubSearch) ID() string   { return "brave" }
func (stubSearch) Name() string { return "Brave" }
func (stubSearch) Search(context.Context, string, websearch.Options) ([]websearch.Result, error) {
	return nil, nil
}

type svcFixture struct {
	svc  *Service
	repo *svcRepo
	pipe *fakePipe
	reg  *websearch.Registry
}

func newSvc(t *testing.T, personal []string, reg *websearch.Registry) svcFixture {
	t.Helper()
	pipe := &fakePipe{fn: func(ctx context.Context, req Request, em Emitter) (*Result, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	cfg := config.DeepResearchConfig{
		Presets:      map[string]config.DeepResearchPreset{"standard": {Sections: 5}, "quick": {Sections: 3}},
		OllamaNumCtx: 16384,
	}
	runner, _ := newTestRunner(pipe, cfg)
	repo := newSvcRepo()
	svc := NewService(repo, runner, fakeSettings{personal}, ownerKBs{map[string]string{"kb1": "u1", "kb2": "u2"}}, cfg)
	return svcFixture{svc, repo, pipe, reg}
}

func userCtx(reg *websearch.Registry) context.Context {
	ctx := websearch.WithRegistry(context.Background(), reg)
	ctx = llm.WithClients(ctx, map[llm.Provider]llm.Client{
		llm.ProviderOpenAI: newFakeLLM(nil), llm.ProviderOllama: newFakeLLM(nil),
	})
	return llm.WithPreferences(ctx, llm.Preferences{Models: map[string]string{"openai": "gpt-x"}})
}

const goodQuery = "What is reciprocal rank fusion?"

func TestCreate_RequiresPersonalKey(t *testing.T) {
	f := newSvc(t, nil, websearch.NewRegistryFrom("", stubSearch{}))
	_, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery})
	if !errors.Is(err, ErrNoPersonalKey) {
		t.Fatalf("err = %v", err)
	}
	if f.repo.count() != 0 {
		t.Fatal("row stored")
	}
}

func TestCreate_RejectsOtherUsersKB(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom("", stubSearch{}))
	for _, id := range []string{"kb2", "missing"} {
		_, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery, SourcesMode: "kb", KBIDs: []string{id}})
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Msg != "Unknown knowledge base" {
			t.Fatalf("%s: err = %v", id, err)
		}
	}
}

func TestCreate_RejectsOwnGraphSection(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom("", stubSearch{}))
	f.svc.kbs = graphSection{}
	_, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery, SourcesMode: "kb", KBIDs: []string{"s1"}})
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Msg != "Unknown knowledge base" {
		t.Fatalf("err = %v", err)
	}
}

// graphSection answers every id with a section of Graph owned by u1.
type graphSection struct {
	repository.KnowledgeBaseRepository
}

func (graphSection) GetByID(_ context.Context, id string) (*models.KnowledgeBase, error) {
	return &models.KnowledgeBase{ID: id, UserID: "u1", Type: models.KBTypeGraph}, nil
}

func TestCreate_KBOnlyWithoutWebEngine(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom(""))
	rep, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery, SourcesMode: "kb", KBIDs: []string{"kb1"}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != "queued" || rep.LLMProvider != "openai" || rep.LLMModel != "gpt-x" || rep.Preset != "standard" {
		t.Fatalf("report = %+v", rep)
	}
	f.cancelAndWait(t, "u1", rep.ID)

	f2 := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom(""))
	_, err = f2.svc.Create(userCtx(f2.reg), "u1", CreateInput{Query: goodQuery, SourcesMode: "web"})
	if !errors.Is(err, ErrWebUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestCreate_QueryLength(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom("", stubSearch{}))
	_, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: "123456789"})
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v", err)
	}
}

func TestCreate_BusyDeletesRow(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom("", stubSearch{}))
	first, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery})
	if err != nil {
		t.Fatal(err)
	}
	defer f.cancelAndWait(t, "u1", first.ID)
	_, err = f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery})
	var busy *ErrUserBusy
	if !errors.As(err, &busy) || busy.ReportID != first.ID {
		t.Fatalf("err = %v", err)
	}
	if f.repo.count() != 1 {
		t.Fatalf("rows = %d, want 1", f.repo.count())
	}
}

func TestCreate_OllamaGetsNumCtx(t *testing.T) {
	f := newSvc(t, []string{"ollama"}, websearch.NewRegistryFrom("", stubSearch{}))
	got := make(chan Request, 1)
	f.pipe.fn = func(ctx context.Context, req Request, em Emitter) (*Result, error) {
		got <- req
		return okResult(), nil
	}
	if _, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery, Provider: "ollama", Preset: "quick"}); err != nil {
		t.Fatal(err)
	}
	req := <-got
	if req.NumCtx != 16384 || req.PresetName != "Quick" {
		t.Fatalf("req = %+v", req)
	}
}

func TestGet_OtherUserIsNotFound(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom("", stubSearch{}))
	rep, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery})
	if err != nil {
		t.Fatal(err)
	}
	defer f.cancelAndWait(t, "u1", rep.ID)
	ctx := context.Background()
	if _, err := f.svc.Get(ctx, "u2", rep.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get err = %v", err)
	}
	if err := f.svc.Cancel(ctx, "u2", rep.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Cancel err = %v", err)
	}
	if err := f.svc.Delete(ctx, "u2", rep.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete err = %v", err)
	}
	if _, _, _, err := f.svc.Events(ctx, "u2", rep.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Events err = %v", err)
	}
	if _, err := f.svc.Get(ctx, "u2", "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
	if _, err := f.svc.Get(ctx, "u1", rep.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEvents_NotLiveIsTerminalReplay(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom("", stubSearch{}))
	f.repo.reports["r1"] = &models.ResearchReport{ID: "r1", UserID: "u1", Status: "completed"}
	f.repo.events["r1"] = []*models.ResearchEvent{{ReportID: "r1", Seq: 1, Type: "status", Data: `{"status":"running"}`}, {ReportID: "r1", Seq: 2, Type: "complete", Data: `{}`}}
	replay, live, stop, err := f.svc.Events(context.Background(), "u1", "r1", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if live != nil || len(replay) != 1 || replay[0].Seq != 2 {
		t.Fatalf("replay=%+v live=%v", replay, live)
	}
}

// cancelAndWait cancels the run and waits (bounded) for the goroutine to end.
func (f svcFixture) cancelAndWait(t *testing.T, user, id string) {
	t.Helper()
	if err := f.svc.Cancel(context.Background(), user, id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "run to finish", func() bool { _, active := f.svc.runner.Active(user); return !active })
}

func TestCreate_UnknownPresetListsKeys(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom("", stubSearch{}))
	_, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery, Preset: "huge"})
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Msg != "Unknown preset (use one of: quick, standard)" {
		t.Fatalf("err = %v", err)
	}
}

func TestCreate_ReturnsTimestamps(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom("", stubSearch{}))
	rep, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery})
	if err != nil {
		t.Fatal(err)
	}
	if rep.CreatedAt.IsZero() || rep.UpdatedAt.IsZero() {
		t.Fatal("zero timestamps")
	}
	f.cancelAndWait(t, "u1", rep.ID)
}

func TestCreate_ModelTooLong(t *testing.T) {
	f := newSvc(t, []string{"openai"}, websearch.NewRegistryFrom("", stubSearch{}))
	_, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery, Model: strings.Repeat("m", 101)})
	var ve *ValidationError
	if !errors.As(err, &ve) || f.repo.count() != 0 {
		t.Fatalf("err = %v rows=%d", err, f.repo.count())
	}
	rep, err := f.svc.Create(userCtx(f.reg), "u1", CreateInput{Query: goodQuery, Model: strings.Repeat("é", 100)})
	if err != nil {
		t.Fatalf("100 characters must be accepted: %v", err)
	}
	f.cancelAndWait(t, "u1", rep.ID)
}

type namedSearch struct{ id string }

func (n namedSearch) ID() string   { return n.id }
func (n namedSearch) Name() string { return n.id }
func (namedSearch) Search(context.Context, string, websearch.Options) ([]websearch.Result, error) {
	return nil, nil
}

// The engine chosen from the user's registry in ctx reaches the run request.
func TestCreate_PassesChosenEngineToRun(t *testing.T) {
	reg := websearch.NewRegistryFrom("", namedSearch{"tavily"}, namedSearch{"serpapi"})
	f := newSvc(t, []string{"openai"}, reg)
	got := make(chan string, 1)
	f.pipe.fn = func(ctx context.Context, req Request, em Emitter) (*Result, error) {
		got <- req.Web.(websearch.Provider).ID()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	rep, err := f.svc.Create(userCtx(reg), "u1", CreateInput{Query: goodQuery, SearchProvider: "serpapi"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-got:
		if id != "serpapi" {
			t.Fatalf("engine = %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run never started")
	}
	f.cancelAndWait(t, "u1", rep.ID)
}
