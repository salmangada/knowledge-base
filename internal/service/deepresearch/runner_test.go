package deepresearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// memRepo is an in-memory ResearchReportRepository.
type memRepo struct {
	mu          sync.Mutex
	status      map[string]string
	errMsg      map[string]string
	events      map[string][]*models.ResearchEvent
	outlines    map[string]string
	results     map[string]string
	interrupted int
	onAppend    func(*models.ResearchEvent) // optional hook, runs before the event is stored
}

func newMemRepo() *memRepo {
	return &memRepo{status: map[string]string{}, errMsg: map[string]string{},
		events: map[string][]*models.ResearchEvent{}, outlines: map[string]string{}, results: map[string]string{}}
}

func (m *memRepo) Create(context.Context, *models.ResearchReport) error { return nil }
func (m *memRepo) GetByID(context.Context, string) (*models.ResearchReport, error) {
	return nil, repository.ErrNotFound
}
func (m *memRepo) ListByUserID(context.Context, string, int) ([]*models.ResearchReport, error) {
	return nil, nil
}
func (m *memRepo) SetStatus(_ context.Context, id, status, e string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status[id], m.errMsg[id] = status, e
	return nil
}
func (m *memRepo) SaveOutline(_ context.Context, id, title, js string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.outlines[id] = title + "|" + js
	return nil
}
func (m *memRepo) SaveResult(_ context.Context, id, title, md, _, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status[id] = "completed"
	m.results[id] = title + "|" + md
	return nil
}
func (m *memRepo) Delete(context.Context, string) error { return nil }
func (m *memRepo) MarkInterrupted(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.interrupted++
	return 1, nil
}
func (m *memRepo) AppendEvent(_ context.Context, e *models.ResearchEvent) error {
	if m.onAppend != nil {
		m.onAppend(e)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *e
	m.events[e.ReportID] = append(m.events[e.ReportID], &cp)
	return nil
}
func (m *memRepo) EventsAfter(_ context.Context, id string, after int) ([]*models.ResearchEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*models.ResearchEvent
	for _, e := range m.events[id] {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out, nil
}
func (m *memRepo) getStatus(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status[id]
}
func (m *memRepo) hasSeq(id string, seq int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.events[id] {
		if e.Seq == seq {
			return true
		}
	}
	return false
}

// fakePipe runs fn for each Run call.
type fakePipe struct {
	mu    sync.Mutex
	calls int
	fn    func(ctx context.Context, req Request, em Emitter) (*Result, error)
}

func (f *fakePipe) Run(ctx context.Context, req Request, em Emitter) (*Result, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return f.fn(ctx, req, em)
}
func (f *fakePipe) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func okResult() *Result {
	return &Result{Title: "T", Markdown: "# T\nbody", Sources: []*Source{{ID: 1}}, Stats: Stats{Words: 2}}
}

func newTestRunner(p runPipeline, cfg config.DeepResearchConfig) (*Runner, *memRepo) {
	repo := newMemRepo()
	if cfg.MaxConcurrentRuns == 0 {
		cfg.MaxConcurrentRuns = 2
	}
	if cfg.RunTimeout == 0 {
		cfg.RunTimeout = time.Minute
	}
	return NewRunner(repo, p, cfg), repo
}

func rep(id, user string) *models.ResearchReport {
	return &models.ResearchReport{ID: id, UserID: user, Status: "queued"}
}

func waitClosed(t *testing.T, ch <-chan Event) []Event {
	t.Helper()
	var evs []Event
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				return evs
			}
			evs = append(evs, e)
		case <-timeout:
			t.Fatal("timed out waiting for run to finish")
		}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestRunner_PersistsBeforePublish(t *testing.T) {
	gate := make(chan struct{})
	p := &fakePipe{fn: func(ctx context.Context, _ Request, em Emitter) (*Result, error) {
		<-gate
		em.Emit(ctx, EvPlan, map[string]any{"title": "Plan T"})
		em.Emit(ctx, EvSection, map[string]any{"index": 0})
		return okResult(), nil
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{})
	if err := r.Start(context.Background(), rep("a", "u1"), Request{}); err != nil {
		t.Fatal(err)
	}
	ch, cancel, live := r.Subscribe("a")
	defer cancel()
	if !live {
		t.Fatal("expected live")
	}
	close(gate)
	var seqs []int
	timeout := time.After(5 * time.Second)
loop:
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				break loop
			}
			if e.Seq > 0 && !repo.hasSeq("a", e.Seq) {
				t.Fatalf("event seq %d published before persisted", e.Seq)
			}
			seqs = append(seqs, e.Seq)
		case <-timeout:
			t.Fatal("timeout")
		}
	}
	// plan, section, complete; the "running" status (seq 1) may predate Subscribe.
	if len(seqs) < 3 {
		t.Fatalf("got seqs %v", seqs)
	}
	for i := 1; i < len(seqs); i++ {
		if seqs[i] != seqs[i-1]+1 {
			t.Fatalf("seqs not consecutive: %v", seqs)
		}
	}
	if repo.getStatus("a") != "completed" {
		t.Fatalf("status = %s", repo.getStatus("a"))
	}
	if repo.outlines["a"] == "" {
		t.Fatal("outline not saved")
	}
	if _, ok := r.Active("u1"); ok {
		t.Fatal("user lock not released")
	}
	if _, _, live := r.Subscribe("a"); live {
		t.Fatal("finished run should not be live")
	}
}

func TestRunner_DeltaNotPersisted(t *testing.T) {
	gate := make(chan struct{})
	p := &fakePipe{fn: func(ctx context.Context, _ Request, em Emitter) (*Result, error) {
		<-gate
		em.Emit(ctx, EvDelta, map[string]any{"text": "hi"})
		return okResult(), nil
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	ch, cancel, _ := r.Subscribe("a")
	defer cancel()
	close(gate)
	var sawDelta bool
	for _, e := range waitClosed(t, ch) {
		if e.Type == EvDelta {
			sawDelta = true
			if e.Seq != 0 {
				t.Fatalf("delta seq = %d", e.Seq)
			}
		}
	}
	if !sawDelta {
		t.Fatal("delta not published")
	}
	for _, e := range repo.events["a"] {
		if e.Type == EvDelta {
			t.Fatal("delta persisted")
		}
	}
}

func TestRunner_SecondRunForUserRejected(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	p := &fakePipe{fn: func(ctx context.Context, _ Request, _ Emitter) (*Result, error) {
		started <- struct{}{}
		<-release
		return okResult(), nil
	}}
	r, _ := newTestRunner(p, config.DeepResearchConfig{})
	if err := r.Start(context.Background(), rep("a", "u1"), Request{}); err != nil {
		t.Fatal(err)
	}
	err := r.Start(context.Background(), rep("b", "u1"), Request{})
	var busy *ErrUserBusy
	if !errors.As(err, &busy) || busy.ReportID != "a" {
		t.Fatalf("err = %v", err)
	}
	if id, ok := r.Active("u1"); !ok || id != "a" {
		t.Fatalf("Active = %q %v", id, ok)
	}
	if err := r.Start(context.Background(), rep("c", "u2"), Request{}); err != nil {
		t.Fatalf("other user: %v", err)
	}
	close(release)
	ch, cancel, live := r.Subscribe("a")
	defer cancel()
	if live {
		waitClosed(t, ch)
	}
}

func TestRunner_ServerConcurrencyQueues(t *testing.T) {
	release := make(chan struct{})
	started := make(chan string, 2)
	p := &fakePipe{fn: func(ctx context.Context, req Request, _ Emitter) (*Result, error) {
		started <- req.Query
		<-release
		return okResult(), nil
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{MaxConcurrentRuns: 1})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{Query: "a"})
	if q := <-started; q != "a" {
		t.Fatal(q)
	}
	repo.SetStatus(context.Background(), "b", "queued", "")
	_ = r.Start(context.Background(), rep("b", "u2"), Request{Query: "b"})
	time.Sleep(30 * time.Millisecond)
	if repo.getStatus("b") != "queued" || p.callCount() != 1 {
		t.Fatalf("b should be queued: %s calls=%d", repo.getStatus("b"), p.callCount())
	}
	chB, cancelB, _ := r.Subscribe("b")
	defer cancelB()
	close(release)
	select {
	case q := <-started:
		if q != "b" {
			t.Fatal(q)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("b never started")
	}
	waitClosed(t, chB)
	if repo.getStatus("b") != "completed" {
		t.Fatalf("b status = %s", repo.getStatus("b"))
	}
}

func TestRunner_CancelSetsCancelled(t *testing.T) {
	running := make(chan struct{})
	p := &fakePipe{fn: func(ctx context.Context, _ Request, _ Emitter) (*Result, error) {
		close(running)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	ch, cancel, _ := r.Subscribe("a")
	defer cancel()
	<-running
	if !r.Cancel("a") {
		t.Fatal("Cancel returned false")
	}
	evs := waitClosed(t, ch)
	if repo.getStatus("a") != "cancelled" {
		t.Fatalf("status = %s", repo.getStatus("a"))
	}
	last := evs[len(evs)-1]
	var d struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(last.Data, &d)
	if last.Type != EvStatus || d.Status != "cancelled" {
		t.Fatalf("last event = %+v", last)
	}
	if !repo.hasSeq("a", last.Seq) {
		t.Fatal("terminal event not persisted")
	}
	if r.Cancel("a") {
		t.Fatal("Cancel on finished run should be false")
	}
}

func TestRunner_CancelWhileQueued(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	p := &fakePipe{fn: func(ctx context.Context, _ Request, _ Emitter) (*Result, error) {
		started <- struct{}{}
		<-release
		return okResult(), nil
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{MaxConcurrentRuns: 1})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	<-started
	_ = r.Start(context.Background(), rep("b", "u2"), Request{})
	ch, cancel, _ := r.Subscribe("b")
	defer cancel()
	r.Cancel("b")
	waitClosed(t, ch)
	if repo.getStatus("b") != "cancelled" || p.callCount() != 1 {
		t.Fatalf("status=%s calls=%d", repo.getStatus("b"), p.callCount())
	}
	close(release)
}

func TestRunner_TimeoutFailsTooLong(t *testing.T) {
	p := &fakePipe{fn: func(ctx context.Context, _ Request, _ Emitter) (*Result, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{RunTimeout: 50 * time.Millisecond})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	ch, cancel, live := r.Subscribe("a")
	defer cancel()
	if live {
		evs := waitClosed(t, ch)
		if evs[len(evs)-1].Type != EvError {
			t.Fatalf("last = %+v", evs[len(evs)-1])
		}
	}
	waitFor(t, "failed", func() bool { return repo.getStatus("a") == "failed" })
	waitFor(t, "run to finish", func() bool { _, ok := r.Active("u1"); return !ok })
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if repo.errMsg["a"] != "Took too long" {
		t.Fatalf("err = %q", repo.errMsg["a"])
	}
	evs := repo.events["a"]
	if last := evs[len(evs)-1]; last.Type != EvError {
		t.Fatalf("last persisted event = %s", last.Type)
	}
}

func TestRunner_KeepsUserContextValues(t *testing.T) {
	type result struct {
		hasClients bool
		cancelled  bool
	}
	gate := make(chan struct{})
	out := make(chan result, 1)
	p := &fakePipe{fn: func(ctx context.Context, _ Request, _ Emitter) (*Result, error) {
		<-gate
		out <- result{llm.ClientsFromContext(ctx) != nil, ctx.Err() != nil}
		return okResult(), nil
	}}
	r, _ := newTestRunner(p, config.DeepResearchConfig{})
	uctx, ucancel := context.WithCancel(llm.WithClients(context.Background(),
		map[llm.Provider]llm.Client{llm.ProviderOpenAI: &fakeLLM{}}))
	if err := r.Start(uctx, rep("a", "u1"), Request{}); err != nil {
		t.Fatal(err)
	}
	ucancel()
	close(gate)
	select {
	case res := <-out:
		if !res.hasClients || res.cancelled {
			t.Fatalf("%+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout")
	}
}

func TestRunner_RecoverOnStartup(t *testing.T) {
	r, repo := newTestRunner(&fakePipe{}, config.DeepResearchConfig{})
	if err := r.RecoverOnStartup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if repo.interrupted != 1 {
		t.Fatal("MarkInterrupted not called")
	}
}

func TestRunner_SubscriberCancelUnblocksAndIsIdempotent(t *testing.T) {
	gate := make(chan struct{})
	p := &fakePipe{fn: func(ctx context.Context, _ Request, em Emitter) (*Result, error) {
		<-gate
		for i := 0; i < 600; i++ { // more than the 256 buffer
			em.Emit(ctx, EvSection, map[string]any{"i": i})
		}
		return okResult(), nil
	}}
	r, _ := newTestRunner(p, config.DeepResearchConfig{})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	_, cancel, _ := r.Subscribe("a") // never reads
	close(gate)
	time.Sleep(20 * time.Millisecond) // let the send block on the full buffer
	cancel()
	cancel()
	waitFor(t, "run finish", func() bool { _, ok := r.Active("u1"); return !ok })
}

func TestRunner_PublishWaitsForPersist(t *testing.T) {
	gate := make(chan struct{})
	entered := make(chan struct{})
	hold := make(chan struct{})
	p := &fakePipe{fn: func(ctx context.Context, _ Request, em Emitter) (*Result, error) {
		<-gate
		em.Emit(ctx, EvSection, map[string]any{"index": 0})
		return okResult(), nil
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{})
	repo.onAppend = func(e *models.ResearchEvent) {
		if e.Type == EvSection {
			close(entered)
			<-hold
		}
	}
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	ch, cancel, _ := r.Subscribe("a")
	defer cancel()
	close(gate)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("section append never started")
	}
	// While the append is blocked, the section event must not be published.
	quiet := time.After(100 * time.Millisecond)
wait:
	for {
		select {
		case e := <-ch:
			if e.Type == EvSection {
				t.Fatal("section event published before it was persisted")
			}
		case <-quiet:
			break wait
		}
	}
	close(hold)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				t.Fatal("channel closed without section event")
			}
			if e.Type == EvSection {
				if !repo.hasSeq("a", e.Seq) {
					t.Fatal("published event not in repo")
				}
				waitClosed(t, ch)
				return
			}
		case <-deadline:
			t.Fatal("section event never published")
		}
	}
}

func TestRunner_SlowSubscriberDropped(t *testing.T) {
	gate := make(chan struct{})
	p := &fakePipe{fn: func(ctx context.Context, _ Request, em Emitter) (*Result, error) {
		<-gate
		for i := 0; i < 300; i++ { // more than the 256 buffer
			em.Emit(ctx, EvSection, map[string]any{"i": i})
		}
		return okResult(), nil
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{})
	r.slowSubTimeout = 20 * time.Millisecond
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	ch, cancel, _ := r.Subscribe("a") // never reads
	defer cancel()
	close(gate)
	waitFor(t, "run to finish", func() bool { _, ok := r.Active("u1"); return !ok })
	if repo.getStatus("a") != "completed" {
		t.Fatalf("status = %s", repo.getStatus("a"))
	}
	n := len(waitClosed(t, ch)) // dropped: buffered events then closed
	if n > subscriberBuffer {
		t.Fatalf("got %d events", n)
	}
}

func TestRunner_PanicFailsRun(t *testing.T) {
	p := &fakePipe{fn: func(context.Context, Request, Emitter) (*Result, error) { panic("boom") }}
	r, repo := newTestRunner(p, config.DeepResearchConfig{MaxConcurrentRuns: 1})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	waitFor(t, "run to finish", func() bool { _, ok := r.Active("u1"); return !ok })
	repo.mu.Lock()
	st, msg := repo.status["a"], repo.errMsg["a"]
	repo.mu.Unlock()
	if st != "failed" || msg != "Research failed unexpectedly" {
		t.Fatalf("status=%s msg=%q", st, msg)
	}
	// The semaphore (size 1) and user lock were released: a new run works.
	p.fn = func(context.Context, Request, Emitter) (*Result, error) { return okResult(), nil }
	if err := r.Start(context.Background(), rep("b", "u1"), Request{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second run", func() bool { return repo.getStatus("b") == "completed" })
}

func TestRunner_NilResultFails(t *testing.T) {
	p := &fakePipe{fn: func(context.Context, Request, Emitter) (*Result, error) { return nil, nil }}
	r, repo := newTestRunner(p, config.DeepResearchConfig{})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	waitFor(t, "failed", func() bool { return repo.getStatus("a") == "failed" })
}

func TestRunner_GenericErrorFails(t *testing.T) {
	p := &fakePipe{fn: func(context.Context, Request, Emitter) (*Result, error) {
		return nil, errors.New("llm exploded")
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{})
	waitFor(t, "run to finish", func() bool { _, ok := r.Active("u1"); return !ok })
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if repo.status["a"] != "failed" || repo.errMsg["a"] != "llm exploded" {
		t.Fatalf("status=%s msg=%q", repo.status["a"], repo.errMsg["a"])
	}
	evs := repo.events["a"]
	if last := evs[len(evs)-1]; last.Type != EvError {
		t.Fatalf("last persisted event = %s", last.Type)
	}
}

func TestRunner_SubscribeUnknownIsClosed(t *testing.T) {
	r, _ := newTestRunner(&fakePipe{}, config.DeepResearchConfig{})
	ch, cancel, live := r.Subscribe("nope")
	cancel()
	if live {
		t.Fatal("live")
	}
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("expected closed channel")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed")
	}
}

func TestRunner_InnerDeadlineGetsFriendlyMessage(t *testing.T) {
	for _, inner := range []error{
		context.DeadlineExceeded,
		fmt.Errorf("openai chat: %w", context.DeadlineExceeded),
		errors.New(`Post "https://api.x/v1": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`),
	} {
		p := &fakePipe{fn: func(context.Context, Request, Emitter) (*Result, error) { return nil, inner }}
		r, repo := newTestRunner(p, config.DeepResearchConfig{})
		_ = r.Start(context.Background(), rep("a", "u1"), Request{})
		waitFor(t, "run to finish", func() bool { _, ok := r.Active("u1"); return !ok })
		repo.mu.Lock()
		st, msg := repo.status["a"], repo.errMsg["a"]
		repo.mu.Unlock()
		if st != "failed" || msg != "A request to the AI provider timed out" {
			t.Fatalf("inner=%v: status=%s msg=%q", inner, st, msg)
		}
	}
}

func TestRunner_ShutdownFailsActiveRuns(t *testing.T) {
	running := make(chan struct{})
	p := &fakePipe{fn: func(ctx context.Context, req Request, _ Emitter) (*Result, error) {
		if req.Query == "a" {
			close(running)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	r, repo := newTestRunner(p, config.DeepResearchConfig{MaxConcurrentRuns: 1})
	_ = r.Start(context.Background(), rep("a", "u1"), Request{Query: "a"})
	<-running
	_ = r.Start(context.Background(), rep("b", "u2"), Request{Query: "b"}) // queued behind a
	chA, cancelA, _ := r.Subscribe("a")
	defer cancelA()
	chB, cancelB, _ := r.Subscribe("b")
	defer cancelB()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	for id, ch := range map[string]<-chan Event{"a": chA, "b": chB} {
		waitClosed(t, ch) // Shutdown returned, so the streams have ended
		repo.mu.Lock()
		st, msg := repo.status[id], repo.errMsg[id]
		evs := repo.events[id]
		repo.mu.Unlock()
		if st != "failed" || msg != "Interrupted by a server shutdown" {
			t.Fatalf("%s: status=%s msg=%q", id, st, msg)
		}
		if last := evs[len(evs)-1]; last.Type != EvError {
			t.Fatalf("%s: last persisted event = %s", id, last.Type)
		}
	}
	if _, ok := r.Active("u1"); ok {
		t.Fatal("run still active after Shutdown")
	}
	if err := r.Start(context.Background(), rep("c", "u3"), Request{}); err == nil {
		t.Fatal("Start after Shutdown should fail")
	}
}
