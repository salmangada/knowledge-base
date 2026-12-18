package deepresearch

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
)

const (
	subscriberBuffer = 256
	terminalTimeout  = 5 * time.Second
	slowSubTimeout   = 2 * time.Second
	defaultTimeout   = 15 * time.Minute
)

// Event is one progress event. Seq is 0 for events that are not persisted
// (deltas).
type Event struct {
	Seq  int             `json:"seq"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// ErrUserBusy means the user already has a queued or running report.
type ErrUserBusy struct{ ReportID string }

func (e *ErrUserBusy) Error() string {
	return "a research run is already active: " + e.ReportID
}

type runPipeline interface {
	Run(ctx context.Context, req Request, em Emitter) (*Result, error)
}

type subscriber struct {
	ch   chan Event
	done chan struct{}
	once sync.Once
}

// run is the live state of one report. emitMu serialises seq assignment,
// persistence and publication so subscribers see events in seq order.
type run struct {
	id, userID string
	ctx        context.Context
	cancel     context.CancelFunc
	// shutdown is set when the run was cancelled by Runner.Shutdown.
	shutdown atomic.Bool

	emitMu sync.Mutex
	seq    int

	subMu  sync.Mutex
	subs   map[*subscriber]struct{}
	closed bool
}

// Runner executes pipeline runs in the background.
type Runner struct {
	repo repository.ResearchReportRepository
	p    runPipeline
	cfg  config.DeepResearchConfig
	sem  chan struct{}

	slowSubTimeout time.Duration

	mu      sync.Mutex
	runs    map[string]*run
	byUser  map[string]string
	closing bool           // set by Shutdown; no new runs start
	wg      sync.WaitGroup // one per started run, done after finish
}

// ErrShuttingDown is returned by Start once Shutdown has begun.
var ErrShuttingDown = errors.New("the server is shutting down")

func NewRunner(repo repository.ResearchReportRepository, p runPipeline, cfg config.DeepResearchConfig) *Runner {
	n := cfg.MaxConcurrentRuns
	if n < 1 {
		n = 1
	}
	if cfg.RunTimeout <= 0 {
		cfg.RunTimeout = defaultTimeout
	}
	return &Runner{
		repo: repo, p: p, cfg: cfg, slowSubTimeout: slowSubTimeout,
		sem:    make(chan struct{}, n),
		runs:   map[string]*run{},
		byUser: map[string]string{},
	}
}

// Start registers the run and returns; the work happens in a goroutine.
// ctx only supplies values (e.g. the user's LLM clients); its cancellation
// does not stop the run.
func (r *Runner) Start(ctx context.Context, rep *models.ResearchReport, req Request) error {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return ErrShuttingDown
	}
	if id, ok := r.byUser[rep.UserID]; ok {
		r.mu.Unlock()
		return &ErrUserBusy{ReportID: id}
	}
	rctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	ru := &run{id: rep.ID, userID: rep.UserID, ctx: rctx, cancel: cancel, subs: map[*subscriber]struct{}{}}
	r.runs[rep.ID] = ru
	r.byUser[rep.UserID] = rep.ID
	r.wg.Add(1)
	r.mu.Unlock()

	go r.execute(ru, req)
	return nil
}

// outcome is what work observed about a run, so finish can classify it by
// run-ctx state rather than by the pipeline's error.
type outcome struct {
	res      *Result
	err      error
	timedOut bool
}

const (
	msgUnexpected      = "Research failed unexpectedly"
	msgShutdown        = "Interrupted by a server shutdown"
	msgProviderTimeout = "A request to the AI provider timed out"
)

func (r *Runner) execute(ru *run, req Request) {
	defer r.wg.Done()
	defer ru.cancel()
	r.finish(ru, r.work(ru, req))
}

// failureMessage is the user-facing text for a failed run. A context error
// from an inner call (the run itself is still alive) is a provider timeout,
// not something to show raw.
func failureMessage(err error) string {
	if err == nil {
		return msgUnexpected
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return msgProviderTimeout
	}
	s := err.Error()
	for _, raw := range []string{"context deadline exceeded", "context canceled", "Client.Timeout exceeded"} {
		if strings.Contains(s, raw) {
			return msgProviderTimeout
		}
	}
	return s
}

// work waits for a slot, runs the pipeline and recovers from panics. The
// semaphore is released by defer exactly once.
func (r *Runner) work(ru *run, req Request) (out outcome) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("deepresearch: run panicked", "report", ru.id, "panic", p, "stack", string(debug.Stack()))
			out = outcome{err: errors.New(msgUnexpected)}
		}
	}()

	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ru.ctx.Done():
		return outcome{err: ru.ctx.Err()}
	}

	ctx, cancel := context.WithTimeout(ru.ctx, r.cfg.RunTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return outcome{err: err, timedOut: errors.Is(err, context.DeadlineExceeded) && ru.ctx.Err() == nil}
	}
	pctx, pcancel := persistCtx(ctx)
	if err := r.repo.SetStatus(pctx, ru.id, "running", ""); err != nil {
		slog.Error("deepresearch: set running", "report", ru.id, "error", err)
	}
	pcancel()
	r.emit(ru, ctx, EvStatus, map[string]any{"status": "running"})
	res, err := r.p.Run(ctx, req, &runEmitter{r: r, ru: ru})
	if res == nil && err == nil {
		err = errors.New(msgUnexpected)
	}
	return outcome{res: res, err: err, timedOut: errors.Is(ctx.Err(), context.DeadlineExceeded) && ru.ctx.Err() == nil}
}

// persistCtx is a bounded context that survives cancellation of ctx.
func persistCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), terminalTimeout)
}

// finish persists the terminal state and event, releases the locks, and
// closes every subscriber channel.
func (r *Runner) finish(ru *run, out outcome) {
	defer func() {
		r.mu.Lock()
		delete(r.runs, ru.id)
		if r.byUser[ru.userID] == ru.id {
			delete(r.byUser, ru.userID)
		}
		r.mu.Unlock()

		ru.emitMu.Lock() // no emit is in flight past this point
		ru.subMu.Lock()
		ru.closed = true
		for s := range ru.subs {
			close(s.ch)
		}
		ru.subs = nil
		ru.subMu.Unlock()
		ru.emitMu.Unlock()
	}()

	ctx, cancel := persistCtx(ru.ctx)
	defer cancel()

	switch {
	case out.res != nil && out.err == nil:
		sources, err := json.Marshal(out.res.Sources)
		if err != nil {
			slog.Error("deepresearch: marshal sources", "report", ru.id, "error", err)
			sources = []byte("[]")
		}
		stats, err := json.Marshal(out.res.Stats)
		if err != nil {
			slog.Error("deepresearch: marshal stats", "report", ru.id, "error", err)
			stats = []byte("{}")
		}
		if err := r.repo.SaveResult(ctx, ru.id, out.res.Title, out.res.Markdown, string(sources), string(stats)); err != nil {
			slog.Error("deepresearch: save result", "report", ru.id, "error", err)
			r.fail(ctx, ru, "Failed to save the report")
		} else {
			r.emit(ru, ctx, EvComplete, map[string]any{
				"report_id": ru.id, "words": out.res.Stats.Words, "sources": len(out.res.Sources),
			})
		}
	case ru.ctx.Err() != nil && ru.shutdown.Load():
		r.fail(ctx, ru, msgShutdown)
	case ru.ctx.Err() != nil: // cancelled via Cancel
		if err := r.repo.SetStatus(ctx, ru.id, "cancelled", ""); err != nil {
			slog.Error("deepresearch: set cancelled", "report", ru.id, "error", err)
		}
		r.emit(ru, ctx, EvStatus, map[string]any{"status": "cancelled"})
	case out.timedOut:
		r.fail(ctx, ru, "Took too long")
	default:
		r.fail(ctx, ru, failureMessage(out.err))
	}
}

func (r *Runner) fail(ctx context.Context, ru *run, msg string) {
	if err := r.repo.SetStatus(ctx, ru.id, "failed", msg); err != nil {
		slog.Error("deepresearch: set failed", "report", ru.id, "error", err)
	}
	r.emit(ru, ctx, EvError, map[string]any{"message": msg})
}

type runEmitter struct {
	r  *Runner
	ru *run
}

func (e *runEmitter) Emit(ctx context.Context, typ string, data any) {
	e.r.emit(e.ru, ctx, typ, data)
}

// emit persists (except deltas) then publishes. ctx bounds the blocking
// publish; persistence uses a bounded, non-cancelled context.
func (r *Runner) emit(ru *run, ctx context.Context, typ string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		slog.Error("deepresearch: marshal event", "report", ru.id, "type", typ, "error", err)
		return
	}
	ev := Event{Type: typ, Data: raw}

	ru.emitMu.Lock()
	defer ru.emitMu.Unlock()

	if typ != EvDelta {
		ru.seq++
		ev.Seq = ru.seq
		pctx, pcancel := persistCtx(ctx)
		if err := r.repo.AppendEvent(pctx, &models.ResearchEvent{
			ReportID: ru.id, Seq: ev.Seq, Type: typ, Data: string(raw),
		}); err != nil {
			slog.Error("deepresearch: append event", "report", ru.id, "seq", ev.Seq, "error", err)
		}
		pcancel()
		if typ == EvPlan {
			var p struct {
				Title string `json:"title"`
			}
			_ = json.Unmarshal(raw, &p)
			pctx, pcancel := persistCtx(ctx)
			if err := r.repo.SaveOutline(pctx, ru.id, p.Title, string(raw)); err != nil {
				slog.Error("deepresearch: save outline", "report", ru.id, "error", err)
			}
			pcancel()
		}
	}

	ru.subMu.Lock()
	subs := make([]*subscriber, 0, len(ru.subs))
	for s := range ru.subs {
		subs = append(subs, s)
	}
	ru.subMu.Unlock()

	for _, s := range subs {
		select {
		case s.ch <- ev:
			continue
		default:
		}
		if typ == EvDelta {
			continue // slow subscriber: drop the delta
		}
		timer := time.NewTimer(r.slowSubTimeout)
		select {
		case s.ch <- ev:
		case <-s.done:
		case <-ctx.Done():
			r.dropSubscriber(ru, s)
		case <-timer.C:
			r.dropSubscriber(ru, s)
		}
		timer.Stop()
	}
}

// dropSubscriber closes and removes a subscriber that could not keep up. It
// is only called from emit (under emitMu), the sole sender.
func (r *Runner) dropSubscriber(ru *run, s *subscriber) {
	ru.subMu.Lock()
	defer ru.subMu.Unlock()
	if _, ok := ru.subs[s]; ok {
		delete(ru.subs, s)
		close(s.ch)
	}
}

// Subscribe attaches a live listener to a run. live is false (with a closed
// channel and a no-op cancel) when no run is active for reportID.
//
// Ordering contract for replay: every seq'd event is appended to the repo
// before it is published, and the subscriber set is read after that. So a
// caller that Subscribes first, then reads EventsAfter from the repo, then
// drops channel events with seq <= the last replayed seq, sees every event
// exactly once. Deltas (seq 0) are live-only. The channel is closed when the
// run finishes. A subscriber whose buffer stays full for a seq'd event for 2s
// (or whose run ctx ends) is dropped: its channel is closed and removed, so one
// stuck reader cannot stall the run; the client replays from the DB after its
// last seq. Deltas are simply dropped when the buffer is full. cancel is
// idempotent and unblocks a pending send.
func (r *Runner) Subscribe(reportID string) (<-chan Event, func(), bool) {
	r.mu.Lock()
	ru := r.runs[reportID]
	r.mu.Unlock()
	if ru != nil {
		s := &subscriber{ch: make(chan Event, subscriberBuffer), done: make(chan struct{})}
		ru.subMu.Lock()
		if !ru.closed {
			ru.subs[s] = struct{}{}
			ru.subMu.Unlock()
			cancel := func() {
				s.once.Do(func() {
					close(s.done)
					ru.subMu.Lock()
					delete(ru.subs, s)
					ru.subMu.Unlock()
				})
			}
			return s.ch, cancel, true
		}
		ru.subMu.Unlock()
	}
	ch := make(chan Event)
	close(ch)
	return ch, func() {}, false
}

// Cancel stops an active (queued or running) report. It reports whether one
// was found.
func (r *Runner) Cancel(reportID string) bool {
	r.mu.Lock()
	ru := r.runs[reportID]
	r.mu.Unlock()
	if ru == nil {
		return false
	}
	ru.cancel()
	return true
}

// Shutdown stops accepting runs, cancels every active (queued or running) run
// and marks it failed with a terminal event, so open event streams end. It
// waits for the runs to finish or for ctx to end.
func (r *Runner) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	r.closing = true
	for _, ru := range r.runs {
		ru.shutdown.Store(true)
		ru.cancel()
	}
	r.mu.Unlock()

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Active returns the user's active report ID.
func (r *Runner) Active(userID string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.byUser[userID]
	return id, ok
}

// RecoverOnStartup fails runs left queued or running by a previous process.
func (r *Runner) RecoverOnStartup(ctx context.Context) error {
	n, err := r.repo.MarkInterrupted(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Info("deepresearch: marked interrupted runs", "count", n)
	}
	return nil
}
