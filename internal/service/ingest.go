package service

// Document ingestion runs as a queue kept in the documents table, so no work
// is lost when the server stops or crashes:
//
//   - A worker claims a due document (pending, or processing with an expired
//     lease) and holds a lease on it, renewed while it works.
//   - The pipeline is split into stages; each finished stage is saved, so a
//     retry resumes after it instead of starting over:
//       parse (or copy) → enrich (questions) → embed → finalize
//   - A failed attempt is retried with backoff, up to ingestMaxAttempts;
//     permanent errors (unsupported file, no text, rejected key) fail at once.
//   - On shutdown a worker hands its document back; if the process dies, the
//     lease runs out and another worker takes the document over.
//
// Every write by a worker carries its lease token, so a worker that lost the
// document (deleted, restarted, taken over) cannot overwrite the new state.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/salman/knowledge-base/internal/service/llm"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/trace"
	"github.com/salman/knowledge-base/internal/vectorstore"
	pb "github.com/salman/knowledge-base/proto/docreader"
)

const (
	// ingestMaxAttempts is how many times a document is tried before it fails.
	ingestMaxAttempts = 3
	// ingestRetryBase is the wait before the second attempt; it doubles after.
	ingestRetryBase = 30 * time.Second
	// embedPageSize is how many chunks are embedded and checkpointed at once.
	embedPageSize = 1000
	// upsertBatchSize is how many points go to Qdrant in one request.
	upsertBatchSize = 40
)

// IngestOptions configures the ingest worker pool. Zero values get defaults.
type IngestOptions struct {
	// Workers is how many documents are processed at once (default 2).
	Workers int
	// MaxPerUser caps how many of one user's documents are processed at once,
	// so one large upload cannot hold every worker; 0 means no cap.
	MaxPerUser int
	// Lease is how long a claim lasts without renewal (default 2 minutes).
	// It is renewed every quarter of it.
	Lease time.Duration
	// Poll is how often idle workers look for due documents (default 5s);
	// uploads also wake them at once.
	Poll time.Duration
}

func (o IngestOptions) withDefaults() IngestOptions {
	if o.Workers <= 0 {
		o.Workers = 2
	}
	if o.Lease <= 0 {
		o.Lease = 2 * time.Minute
	}
	if o.Poll <= 0 {
		o.Poll = 5 * time.Second
	}
	return o
}

// StartIngest starts the worker pool and returns at once. The returned stop
// function cancels the workers and waits for them; documents they were
// working on go back to pending and resume on the next start. Call it once,
// before the server takes requests.
func (s *DocumentService) StartIngest(opts IngestOptions) (stop func()) {
	opts = opts.withDefaults()
	ctx, cancel := context.WithCancel(context.Background())
	wake := make(chan struct{}, opts.Workers)
	s.wake = func() {
		for i := 0; i < opts.Workers; i++ {
			select {
			case wake <- struct{}{}:
			default:
				return
			}
		}
	}

	var wg sync.WaitGroup
	for i := 0; i < opts.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.ingestWorker(ctx, opts, wake)
		}()
	}
	log.Printf("Document ingest started: %d workers, at most %d per user", opts.Workers, opts.MaxPerUser)
	return func() {
		cancel()
		wg.Wait()
	}
}

// ingestWorker claims and processes documents until ctx is cancelled. When
// nothing is due it waits for a wake-up or the next poll.
func (s *DocumentService) ingestWorker(ctx context.Context, opts IngestOptions, wake <-chan struct{}) {
	timer := time.NewTimer(0) // look once at startup: earlier runs may have left work
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-timer.C:
		}
		for ctx.Err() == nil {
			doc, err := s.docRepo.ClaimNext(ctx, opts.Lease, opts.MaxPerUser)
			if errors.Is(err, repository.ErrNotFound) {
				break
			}
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("Document ingest: claim failed: %v", err)
				}
				break
			}
			s.runClaimed(ctx, doc, opts)
		}
		timer.Reset(opts.Poll)
	}
}

// runClaimed processes one claimed document with its owner's keys and
// records the outcome: done, retry later, failed, or handed back.
func (s *DocumentService) runClaimed(shutdown context.Context, doc *models.Document, opts IngestOptions) {
	ctx := trace.Ensure(context.Background(), "doc", doc.ID)
	// Outcome writes use their own context: they must happen even when the
	// work was cancelled by shutdown.
	outcome := context.Background()

	if doc.Attempts > ingestMaxAttempts {
		// Each earlier attempt died without recording an outcome (crashes).
		msg := fmt.Sprintf("Gave up after %d attempts", ingestMaxAttempts)
		if prev := strings.TrimPrefix(doc.ErrorMessage, retryPrefix); prev != "" {
			msg += ": " + prev
		}
		s.recordOutcome(outcome, doc, s.docRepo.FailIngest(outcome, doc.ID, doc.LeaseToken, msg))
		return
	}

	trace.Logf(ctx, "Processing document %s (%s): attempt %d, resuming after stage %q",
		doc.ID, doc.FileName, doc.Attempts, doc.Stage)
	ctx, err := s.keys.WithUserKeys(ctx, doc.UserID)
	if err != nil {
		trace.Logf(ctx, "load user keys for document %s: %v", doc.ID, err)
		s.recordOutcome(outcome, doc, s.docRepo.FailIngest(outcome, doc.ID, doc.LeaseToken, "Could not load your settings"))
		return
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopOnShutdown := context.AfterFunc(shutdown, cancel)
	defer stopOnShutdown()

	var lost atomic.Bool
	stopWork := &workerStop{stop: func() {
		lost.Store(true)
		cancel()
	}}
	s.running.Store(doc.ID, stopWork)
	defer s.running.CompareAndDelete(doc.ID, stopWork)
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		s.keepLease(ctx, doc, opts.Lease, &lost, cancel)
	}()

	// A new variable: the lease goroutine above holds ctx.
	counted, calls := llm.WithCallCounter(ctx)
	err = s.process(counted, doc)
	cancel()
	<-renewed
	if n := calls.Load(); n > 0 {
		trace.Logf(ctx, "Processing %s made %d model call(s)", doc.ID, n)
		if aerr := s.docRepo.AddLLMCalls(outcome, doc.ID, n); aerr != nil {
			log.Printf("Document ingest: could not record model calls for %s: %v", doc.ID, aerr)
		}
	}

	var pause *pauseError
	switch {
	case err == nil:
		// The finalize stage recorded the document as ready.
	case lost.Load() || errors.Is(err, repository.ErrLeaseLost):
		trace.Logf(ctx, "Stopped processing %s: it was deleted, paused, restarted or taken over", doc.ID)
		s.cleanupIfDeleted(outcome, doc)
	case errors.As(err, &pause):
		trace.Logf(ctx, "Paused %s: %s", doc.ID, pause.reason)
		s.recordOutcome(outcome, doc, s.docRepo.PauseIngest(outcome, doc.ID, doc.LeaseToken, pause.reason))
	case shutdown.Err() != nil:
		trace.Logf(ctx, "Handing %s back for the next start (stage %q)", doc.ID, doc.Stage)
		s.recordOutcome(outcome, doc, s.docRepo.ReleaseIngest(outcome, doc.ID, doc.LeaseToken))
	case isPermanent(err) || doc.Attempts >= ingestMaxAttempts:
		trace.Logf(ctx, "Document processing failed [%s]: %v", doc.ID, err)
		s.recordOutcome(outcome, doc, s.docRepo.FailIngest(outcome, doc.ID, doc.LeaseToken, err.Error()))
	default:
		wait := ingestRetryBase << (doc.Attempts - 1)
		trace.Logf(ctx, "Document processing attempt %d failed [%s], retrying in %s: %v", doc.Attempts, doc.ID, wait, err)
		s.recordOutcome(outcome, doc, s.docRepo.RetryIngest(outcome, doc.ID, doc.LeaseToken, wait, retryPrefix+err.Error()))
	}
}

// stopWorker stops this process's worker on a document, if any.
func (s *DocumentService) stopWorker(docID string) {
	if w, ok := s.running.Load(docID); ok {
		w.(*workerStop).stop()
	}
}

// workerStop stops one worker.
type workerStop struct{ stop func() }

// retryPrefix marks the error message of a document waiting to be retried.
const retryPrefix = "Retrying: "

// recordOutcome logs a failed outcome write. ErrLeaseLost there means the
// document was deleted or restarted meanwhile, which needs nothing more.
func (s *DocumentService) recordOutcome(ctx context.Context, doc *models.Document, err error) {
	if err != nil && !errors.Is(err, repository.ErrLeaseLost) {
		log.Printf("Document ingest: could not record the outcome for %s: %v", doc.ID, err)
	}
	if errors.Is(err, repository.ErrLeaseLost) {
		s.cleanupIfDeleted(ctx, doc)
	}
}

// keepLease renews the lease until ctx ends. It sets lost and cancels the work when the
// lease is lost or no renewal succeeds for ¾ of the lease.
func (s *DocumentService) keepLease(ctx context.Context, doc *models.Document, lease time.Duration, lost *atomic.Bool, cancel func()) {
	ticker := time.NewTicker(lease / 4)
	defer ticker.Stop()
	held := time.Now() // the claim; a little after the database set it
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		renewing := time.Now()
		ok, err := s.docRepo.RenewLease(ctx, doc.ID, doc.LeaseToken, lease)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			trace.Logf(ctx, "Renewing the lease on %s failed: %v", doc.ID, err)
			if time.Since(held) >= lease*3/4 {
				trace.Logf(ctx, "Stopping work on %s: the lease could not be renewed for %s", doc.ID, time.Since(held).Round(time.Second))
				lost.Store(true)
				cancel()
				return
			}
			continue
		}
		held = renewing
		if !ok {
			lost.Store(true)
			cancel()
			return
		}
	}
}

// cleanupIfDeleted removes what processing wrote for a document that was
// deleted while it ran: the delete's own cleanup may have run before those
// writes.
func (s *DocumentService) cleanupIfDeleted(ctx context.Context, doc *models.Document) {
	if _, err := s.docRepo.GetByID(ctx, doc.ID); errors.Is(err, repository.ErrNotFound) {
		_ = s.purgeDocumentData(ctx, doc) // failures are logged
	}
}

// permanentError is a processing failure that retrying cannot fix.
type permanentError struct{ err error }

func (e permanentError) Error() string { return e.err.Error() }
func (e permanentError) Unwrap() error { return e.err }

func permanent(err error) error { return permanentError{err} }

func isPermanent(err error) bool {
	var p permanentError
	if errors.As(err, &p) {
		return true
	}
	var d *DocReaderError
	if errors.As(err, &d) {
		return d.Permanent()
	}
	return errors.Is(err, ErrEmbeddingKeyRejected) || errors.Is(err, ErrNoEmbeddingKey) || errors.Is(err, ErrEmbeddingQuota)
}

// runStages runs the pipeline from the stage after doc.Stage. It is the
// default DocumentService.process.
func (s *DocumentService) runStages(ctx context.Context, doc *models.Document) error {
	if doc.Stage == models.StageNone {
		// Start clean: an earlier attempt, or an earlier run of a reprocessed
		// document, may have left chunks, vectors or graph data.
		if err := s.purgeDocumentData(ctx, doc); err != nil {
			return fmt.Errorf("failed to clear earlier chunks: %w", err)
		}
		// The same file may already be ready in another of the user's
		// knowledge bases: copy its chunks and vectors instead.
		started := time.Now()
		if copied, ok := s.copyFromReadyCopy(ctx, doc); ok {
			s.saveStep(ctx, doc, models.IngestStep{
				Stage: models.StepCopy, Attempt: doc.Attempts, StartedAt: started.UTC(),
				DurationMS: time.Since(started).Milliseconds(), Status: models.StepOK,
				Detail: map[string]any{"chunks": len(copied), "reason": "same file is ready in another knowledge base"},
			})
			if err := s.advance(ctx, doc, models.StageEmbedded); err != nil {
				return err
			}
		} else {
			if err := s.step(ctx, doc, models.StepParse, func(ctx context.Context) error {
				return s.parseStage(ctx, doc)
			}); err != nil {
				return err
			}
			if err := s.advance(ctx, doc, models.StageParsed); err != nil {
				return err
			}
		}
	}
	if doc.Stage == models.StageParsed {
		if err := s.step(ctx, doc, models.StepQuestions, func(ctx context.Context) error {
			return s.enrichStage(ctx, doc)
		}); err != nil {
			return err
		}
		if err := s.advance(ctx, doc, models.StageEnriched); err != nil {
			return err
		}
	}
	if doc.Stage == models.StageEnriched {
		if err := s.step(ctx, doc, models.StepEmbed, func(ctx context.Context) error {
			return s.embedStage(ctx, doc)
		}); err != nil {
			return err
		}
		if err := s.advance(ctx, doc, models.StageEmbedded); err != nil {
			return err
		}
	}
	if doc.Stage == models.StageEmbedded && s.summariesEnabled() {
		// Best effort: a document without a summary is still usable (chat
		// falls back to excerpts), so only a shutdown or a lost lease stops
		// here; other failures are logged and the document goes on.
		if err := s.step(ctx, doc, models.StepSummarize, func(ctx context.Context) error {
			return s.summarizeStage(ctx, doc)
		}); err != nil {
			if ctx.Err() != nil || errors.Is(err, repository.ErrLeaseLost) {
				return err
			}
			trace.Logf(ctx, "Summary of %s failed (the document stays usable without one): %v", doc.FileName, err)
		}
		if err := s.advance(ctx, doc, models.StageSummarized); err != nil {
			return err
		}
	}
	if doc.Stage == models.StageEmbedded || doc.Stage == models.StageSummarized {
		var chunkCount int
		if err := s.step(ctx, doc, models.StepFinalize, func(ctx context.Context) error {
			n, err := s.finalizeStage(ctx, doc)
			chunkCount = n
			return err
		}); err != nil {
			return err
		}
		// Mark ready last (it clears the lease); a failed summary leaves a notice.
		notice := ""
		if saved, err := s.docRepo.GetByID(ctx, doc.ID); err == nil {
			notice = readyNotice(saved.IngestTrace)
		}
		if err := s.docRepo.CompleteIngest(ctx, doc.ID, doc.LeaseToken, chunkCount, notice); err != nil {
			return err
		}
		trace.Logf(ctx, "Document processed successfully: %s (%d chunks)", doc.FileName, chunkCount)
		return nil
	}
	return permanent(fmt.Errorf("unknown processing stage %q", doc.Stage))
}

// stepNotesKey carries the notes of the step being recorded.
type stepNotesKey struct{}

// stepNotes collects the details a stage reports about its run. Stages may
// note from several goroutines (parallel question batches).
type stepNotes struct {
	mu sync.Mutex
	m  map[string]any
}

// noteStep records a detail of the current stage run for the document's
// trace (see step); without a step being recorded it does nothing.
func noteStep(ctx context.Context, key string, value any) {
	if n, ok := ctx.Value(stepNotesKey{}).(*stepNotes); ok {
		n.mu.Lock()
		n.m[key] = value
		n.mu.Unlock()
	}
}

// addStepCount adds delta to a numeric detail of the current stage run.
func addStepCount(ctx context.Context, key string, delta int) {
	if n, ok := ctx.Value(stepNotesKey{}).(*stepNotes); ok {
		n.mu.Lock()
		v, _ := n.m[key].(int)
		n.m[key] = v + delta
		n.mu.Unlock()
	}
}

// step runs one stage and appends the run (time, outcome, model calls, notes) to the trace.
func (s *DocumentService) step(ctx context.Context, doc *models.Document, stage string, run func(context.Context) error) error {
	started := time.Now()
	calls := llm.CallCount(ctx)
	notes := &stepNotes{m: map[string]any{}}
	err := run(context.WithValue(ctx, stepNotesKey{}, notes))

	st := models.IngestStep{
		Stage:      stage,
		Attempt:    doc.Attempts,
		StartedAt:  started.UTC(),
		DurationMS: time.Since(started).Milliseconds(),
		Status:     models.StepOK,
		ModelCalls: llm.CallCount(ctx) - calls,
	}
	notes.mu.Lock()
	if len(notes.m) > 0 {
		st.Detail = notes.m
	}
	_, skipped := notes.m["skipped"]
	notes.mu.Unlock()
	var pause *pauseError
	switch {
	case errors.As(err, &pause):
		st.Status = models.StepPaused
		st.Error = pause.reason
	case err == nil && skipped:
		st.Status = models.StepSkipped
	case err != nil && (ctx.Err() != nil || errors.Is(err, repository.ErrLeaseLost)):
		st.Status = models.StepStopped
		st.Error = truncate(err.Error(), 300)
	case err != nil:
		st.Status = models.StepFailed
		st.Error = truncate(err.Error(), 300)
	}
	s.saveStep(ctx, doc, st)
	return err
}

// saveStep appends st to a leased document's trace, with its own short deadline.
func (s *DocumentService) saveStep(ctx context.Context, doc *models.Document, st models.IngestStep) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := s.docRepo.AppendIngestStep(wctx, doc.ID, doc.LeaseToken, st)
	if err != nil && !errors.Is(err, repository.ErrLeaseLost) {
		log.Printf("Document ingest: could not record the %s step of %s: %v", st.Stage, doc.ID, err)
	}
}

// advance records that doc finished stage.
func (s *DocumentService) advance(ctx context.Context, doc *models.Document, stage models.IngestStage) error {
	if err := s.docRepo.SetStage(ctx, doc.ID, doc.LeaseToken, stage); err != nil {
		return err
	}
	doc.Stage = stage
	return nil
}

// parseStage streams the file to DocReader and stores the chunks as they
// come back. It succeeds only when DocReader confirms the chunk count it
// sent; anything less is an error, and the retry starts the stage again.
func (s *DocumentService) parseStage(ctx context.Context, doc *models.Document) error {
	if s.docReader == nil {
		return permanent(errors.New("document parser is not available"))
	}
	file, err := s.files.Open(ctx, doc.FilePath)
	if err != nil {
		err = fmt.Errorf("failed to read file: %w", err)
		if errors.Is(err, os.ErrNotExist) {
			return permanent(err)
		}
		return err
	}
	defer file.Close()

	w := &chunkWriter{ctx: ctx, repo: s.chunkRepo, doc: doc}
	started := time.Now()
	done, err := s.docReader.ParseStream(ctx, file, doc.FileSize, doc.FileName, doc.FileType,
		s.config.KnowledgeBase.ChunkSize, s.config.KnowledgeBase.ChunkOverlap, w.add)
	if err != nil {
		return fmt.Errorf("document parsing failed: %w", err)
	}
	total := int(done.GetTotalChunks())
	noteParse(ctx, done, w.count, time.Since(started))
	if err := w.flush(); err != nil {
		return err
	}
	if w.count == 0 {
		return permanent(errors.New("no content extracted from document"))
	}
	if w.count != total {
		return fmt.Errorf("document parsing incomplete: received %d of %d chunks", w.count, total)
	}
	trace.Logf(ctx, "Parsed %s into %d chunks", doc.FileName, w.count)
	return nil
}

// noteParse records DocReader's parse stats in the parse step.
func noteParse(ctx context.Context, done *pb.ParseDone, chunks int, took time.Duration) {
	noteStep(ctx, "chunks", chunks)
	noteStep(ctx, "docreader_ms", took.Milliseconds())
	if p := done.GetParser(); p != "" {
		noteStep(ctx, "parser", p)
	}
	for key, v := range map[string]int64{
		"pages": int64(done.GetPages()), "ocr_pages": int64(done.GetOcrPages()),
		"processes": int64(done.GetProcesses()), "chars": done.GetChars(),
		"receive_ms": done.GetReceiveMs(), "extract_ms": done.GetExtractMs(), "split_ms": done.GetSplitMs(),
	} {
		if v > 0 {
			noteStep(ctx, key, v)
		}
	}
}

// chunkWriter stores streamed chunks as they arrive, linked in order. Each
// chunk is held back until the next one arrives, so its NextChunkID is known
// before it is written.
type chunkWriter struct {
	ctx   context.Context
	repo  repository.ChunkRepository
	doc   *models.Document
	held  *models.Chunk
	count int
}

func (w *chunkWriter) add(batch []*pb.DocChunk) error {
	ready := make([]*models.Chunk, 0, len(batch))
	for _, pc := range batch {
		if int(pc.GetSeq()) != w.count {
			return fmt.Errorf("document parsing out of order: got chunk %d, expected %d", pc.GetSeq(), w.count)
		}
		metadata := pc.GetMetadata()
		if metadata == "" {
			metadata = "{}"
		}
		c := &models.Chunk{
			ID:              uuid.New().String(),
			DocumentID:      w.doc.ID,
			KnowledgeBaseID: w.doc.KnowledgeBaseID,
			Content:         pc.GetContent(),
			ChunkIndex:      w.count,
			TokenCount:      len(strings.Fields(pc.GetContent())),
			Metadata:        metadata,
		}
		w.count++
		if w.held != nil {
			w.held.NextChunkID = c.ID
			c.PrevChunkID = w.held.ID
			ready = append(ready, w.held)
		}
		w.held = c
	}
	return w.write(ready)
}

// flush writes the last held chunk.
func (w *chunkWriter) flush() error {
	if w.held == nil {
		return nil
	}
	err := w.write([]*models.Chunk{w.held})
	w.held = nil
	return err
}

func (w *chunkWriter) write(chunks []*models.Chunk) error {
	if err := w.repo.BatchCreate(w.ctx, chunks); err != nil {
		return fmt.Errorf("failed to save chunks: %w", err)
	}
	return nil
}

// enrichStage adds LLM-generated questions to the chunks (HyDE at index
// time). It is skipped when the user has no model; failed LLM calls only
// leave their chunks without questions.
func (s *DocumentService) enrichStage(ctx context.Context, doc *models.Document) error {
	if s.modelFor(ctx) == nil {
		trace.Logf(ctx, "No model available for %s: skipping question generation", doc.FileName)
		noteStep(ctx, "skipped", "no model key")
		return nil
	}
	chunks, err := s.chunkRepo.ListByDocumentID(ctx, doc.ID)
	if err != nil {
		return fmt.Errorf("failed to load chunks: %w", err)
	}
	if limit := s.config.KnowledgeBase.QuestionConfirmChunks; limit > 0 && !doc.CostApproved {
		if todo := len(chunksWithoutQuestions(chunks)); todo > limit {
			calls := (todo + questionBatchSize - 1) / questionBatchSize
			noteStep(ctx, "chunks", todo)
			noteStep(ctx, "estimated_calls", calls)
			return &pauseError{reason: fmt.Sprintf(
				"Paused before generating questions: %d chunks need about %d model calls. Resume to go ahead.", todo, calls)}
		}
	}
	return s.enrichChunksWithQuestions(ctx, doc, chunks, func(batch []*models.Chunk) error {
		return s.chunkRepo.UpdateMetadata(ctx, batch)
	})
}

// embedStage embeds the chunks that have no vector yet, a page at a time,
// marking each page done once its vectors are stored. A retry resumes with
// the chunks still missing.
func (s *DocumentService) embedStage(ctx context.Context, doc *models.Document) error {
	if s.embedding == nil || s.qdrant == nil {
		return permanent(errors.New("embedding is not available"))
	}
	dimension := s.embedding.Dimension()
	if err := s.qdrant.EnsureCollection(ctx, dimension); err != nil {
		return fmt.Errorf("qdrant collection setup failed: %w", err)
	}

	noteStep(ctx, "provider", s.embedding.Label())
	noteStep(ctx, "batch_size", s.embedding.BatchSize())
	noteStep(ctx, "dimension", dimension)
	if err := s.useCurrentEmbeddingModel(ctx, doc); err != nil {
		return err
	}
	// Record the document's totals; "chunks" counts this attempt.
	if p, err := s.chunkRepo.CountProgress(ctx, doc.ID); err == nil {
		noteStep(ctx, "total", p.Total)
		noteStep(ctx, "already_embedded", p.Embedded)
	}
	embedded := 0
	for {
		chunks, err := s.chunkRepo.ListUnembedded(ctx, doc.ID, embedPageSize)
		if err != nil {
			return fmt.Errorf("failed to load chunks: %w", err)
		}
		if len(chunks) == 0 {
			break
		}
		texts := make([]string, len(chunks))
		for i, c := range chunks {
			texts[i] = buildEmbeddingText(doc.Title, c.Content, c.Metadata)
		}
		vectors, err := s.embedding.BatchEmbedWithPool(ctx, texts)
		if err != nil {
			if errors.Is(err, ErrEmbeddingKeyRejected) || errors.Is(err, ErrNoEmbeddingKey) || errors.Is(err, ErrEmbeddingQuota) {
				return err
			}
			return fmt.Errorf("embedding generation failed: %w", err)
		}

		points := make([]*vectorstore.VectorPoint, len(chunks))
		ids := make([]string, len(chunks))
		for i, c := range chunks {
			if i >= len(vectors) || len(vectors[i]) == 0 {
				return fmt.Errorf("embedding generation returned no vector for chunk %d", c.ChunkIndex)
			}
			points[i] = &vectorstore.VectorPoint{
				ID:              c.ID,
				Vector:          vectors[i],
				DocumentID:      doc.ID,
				KnowledgeBaseID: doc.KnowledgeBaseID,
				ChunkID:         c.ID,
				ChunkIndex:      c.ChunkIndex,
			}
			ids[i] = c.ID
		}
		for start := 0; start < len(points); start += upsertBatchSize {
			end := min(start+upsertBatchSize, len(points))
			if err := s.qdrant.Upsert(ctx, dimension, points[start:end]); err != nil {
				return fmt.Errorf("qdrant upsert failed: %w", err)
			}
		}
		if err := s.chunkRepo.MarkEmbedded(ctx, ids); err != nil {
			return fmt.Errorf("failed to record embedding progress: %w", err)
		}
		embedded += len(chunks)
		noteStep(ctx, "chunks", embedded)
		addStepCount(ctx, "calls", s.embedding.callsFor(len(chunks)))
		trace.Logf(ctx, "Embedded %d chunks of %s so far", embedded, doc.FileName)
	}
	return nil
}

// useCurrentEmbeddingModel re-embeds the document if its vectors came from another model.
func (s *DocumentService) useCurrentEmbeddingModel(ctx context.Context, doc *models.Document) error {
	current := s.embeddingModelLabel()
	if doc.EmbeddingModel == current {
		return nil
	}
	if old := doc.EmbeddingModel; old != "" {
		trace.Logf(ctx, "Embedding model of %s changed from %s to %s: embedding it again", doc.ID, old, current)
		noteStep(ctx, "embedded_again", "embedding model changed from "+old)
		if dim := labelDimension(old); dim > 0 {
			if err := s.qdrant.DeleteByDocumentID(ctx, dim, doc.ID); err != nil {
				return fmt.Errorf("failed to remove vectors of the earlier model: %w", err)
			}
		}
		if err := s.chunkRepo.ResetEmbedded(ctx, doc.ID); err != nil {
			return fmt.Errorf("failed to reset embedding progress: %w", err)
		}
	}
	if err := s.docRepo.SetEmbeddingModel(ctx, doc.ID, doc.LeaseToken, current); err != nil {
		return err
	}
	doc.EmbeddingModel = current
	return nil
}

// labelDimension reads the vector size from an embedding model label
// ("provider/model@1536"); 0 if it has none.
func labelDimension(label string) int {
	i := strings.LastIndex(label, "@")
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(label[i+1:])
	if err != nil {
		return 0
	}
	return n
}

// pauseError pauses the document with reason, keeping its progress.
type pauseError struct{ reason string }

func (e *pauseError) Error() string { return e.reason }

// finalizeStage rebuilds graph and resume data and returns the chunk count.
func (s *DocumentService) finalizeStage(ctx context.Context, doc *models.Document) (int, error) {
	chunks, err := s.chunkRepo.ListByDocumentID(ctx, doc.ID)
	if err != nil {
		return 0, fmt.Errorf("failed to load chunks: %w", err)
	}

	hasModel := s.modelFor(ctx) != nil
	if s.neo4j != nil && s.config.Neo4j.Enable && hasModel {
		if err := s.neo4j.DeleteByDocumentID(ctx, doc.KnowledgeBaseID, doc.ID); err != nil {
			trace.Logf(ctx, "Failed to clear earlier entities of %s: %v", doc.ID, err)
		}
		s.extractAndStoreEntities(ctx, doc, chunks)
	} else {
		trace.Logf(ctx, "Skipping entity extraction: neo4j_nil=%v, neo4j_enable=%v, model=%v",
			s.neo4j == nil, s.config.Neo4j.Enable, hasModel)
	}

	if kb, err := s.kbRepo.GetByID(ctx, doc.KnowledgeBaseID); err == nil && kb.Type == "resume" {
		if s.resumeProfileRepo != nil {
			if err := s.resumeProfileRepo.DeleteByDocumentID(ctx, doc.ID); err != nil {
				trace.Logf(ctx, "Failed to clear the earlier resume profile of %s: %v", doc.ID, err)
			}
		}
		s.processResumeDocument(ctx, doc, chunks)
	}

	return len(chunks), nil
}

// readyNotice returns the notice for a ready document whose latest summary failed ("" if none).
func readyNotice(rawTrace []byte) string {
	var steps []models.IngestStep
	if len(rawTrace) == 0 || json.Unmarshal(rawTrace, &steps) != nil {
		return ""
	}
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].Stage != models.StepSummarize {
			continue
		}
		if steps[i].Status != models.StepFailed {
			return ""
		}
		reason := strings.TrimSpace(steps[i].Error)
		if r := []rune(reason); len(r) > 200 {
			reason = string(r[:200]) + "…"
		}
		if reason == "" {
			reason = "unknown error"
		}
		return "Summary failed: " + reason + " Search and chat work without it; use Summarize again to retry."
	}
	return ""
}
