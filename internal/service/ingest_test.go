package service

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	pb "github.com/salman/knowledge-base/proto/docreader"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// fakeParser is a DocReader server that reads the whole upload, then sends
// the given batches and a done message with total.
type fakeParser struct {
	pb.UnimplementedDocReaderServer
	batches [][]string
	total   int32
	fail    codes.Code // when not OK, abort with this code instead
	mu      sync.Mutex // several workers may parse at once
	gotSize int64
	gotData int
	calls   int
}

func (f *fakeParser) ParseDocumentStream(stream pb.DocReader_ParseDocumentStreamServer) error {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	for {
		req, err := stream.Recv()
		if err != nil {
			break
		}
		f.mu.Lock()
		if h := req.GetHeader(); h != nil {
			f.gotSize = h.GetFileSize()
		}
		f.gotData += len(req.GetData())
		f.mu.Unlock()
	}
	if f.fail != codes.OK {
		return status.Error(f.fail, "parser said no")
	}
	seq := int32(0)
	for _, b := range f.batches {
		batch := &pb.ChunkBatch{}
		for _, text := range b {
			batch.Chunks = append(batch.Chunks, &pb.DocChunk{Seq: seq, Content: text})
			seq++
		}
		if err := stream.Send(&pb.ParseStreamResponse{Payload: &pb.ParseStreamResponse_Batch{Batch: batch}}); err != nil {
			return err
		}
	}
	return stream.Send(&pb.ParseStreamResponse{Payload: &pb.ParseStreamResponse_Done{Done: &pb.ParseDone{TotalChunks: f.total}}})
}

func startFakeParser(t *testing.T, p *fakeParser) *DocReaderClient {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	pb.RegisterDocReaderServer(srv, p)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	c := NewDocReaderClient(lis.Addr().String(), 10*time.Second)
	t.Cleanup(func() { c.Close() })
	return c
}

// storedChunks records BatchCreate calls.
type storedChunks struct {
	repository.ChunkRepository
	mu      sync.Mutex
	chunks  []*models.Chunk
	writes  int
	purged  int
	failDel error
}

func (r *storedChunks) BatchCreate(_ context.Context, cs []*models.Chunk) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writes++
	r.chunks = append(r.chunks, cs...)
	return nil
}

func (r *storedChunks) DeleteByDocumentID(context.Context, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.purged++
	if r.failDel != nil {
		return r.failDel
	}
	r.chunks = nil
	return nil
}

func newParseFixture(t *testing.T, p *fakeParser) (*DocumentService, *storedChunks, *models.Document) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	data := make([]byte, 3<<20+5) // several upload pieces
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Storage.UploadDir = dir
	cfg.KnowledgeBase.ChunkSize = 500
	chunks := &storedChunks{}
	svc := NewDocumentService(newFakeDocRepo(), chunks, &fakeKBRepo{}, startFakeParser(t, p), nil, nil,
		map[llm.Provider]llm.Client{}, fakeUserKeys{}, cfg)
	doc := &models.Document{ID: "d1", UserID: "A", KnowledgeBaseID: "kbA", FileName: "a.txt",
		FileType: "txt", FilePath: path, FileSize: int64(len(data))}
	return svc, chunks, doc
}

func TestParseStage_StoresLinkedChunksInOrder(t *testing.T) {
	p := &fakeParser{batches: [][]string{{"one", "two words", "three"}, {"four", "five"}}, total: 5}
	svc, stored, doc := newParseFixture(t, p)

	if err := svc.parseStage(context.Background(), doc); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.gotSize != doc.FileSize || p.gotData != int(doc.FileSize) {
		t.Fatalf("parser got size %d and %d bytes, want %d", p.gotSize, p.gotData, doc.FileSize)
	}
	cs := stored.chunks
	if len(cs) != 5 {
		t.Fatalf("stored %d chunks, want 5", len(cs))
	}
	if stored.writes < 2 {
		t.Fatalf("chunks must be stored as batches arrive, got %d write(s)", stored.writes)
	}
	for i, c := range cs {
		if c.ChunkIndex != i || c.DocumentID != "d1" || c.KnowledgeBaseID != "kbA" || c.Metadata != "{}" || c.Embedded {
			t.Fatalf("chunk %d: %+v", i, c)
		}
		wantPrev, wantNext := "", ""
		if i > 0 {
			wantPrev = cs[i-1].ID
		}
		if i < len(cs)-1 {
			wantNext = cs[i+1].ID
		}
		if c.PrevChunkID != wantPrev || c.NextChunkID != wantNext {
			t.Fatalf("chunk %d links prev=%q next=%q, want %q %q", i, c.PrevChunkID, c.NextChunkID, wantPrev, wantNext)
		}
	}
	if cs[1].TokenCount != 2 {
		t.Fatalf("token count %d, want 2", cs[1].TokenCount)
	}
}

func TestParseStage_Errors(t *testing.T) {
	cases := []struct {
		name      string
		parser    *fakeParser
		permanent bool
	}{
		{"fewer chunks than DocReader reports", &fakeParser{batches: [][]string{{"a", "b"}}, total: 3}, false},
		{"no text", &fakeParser{total: 0}, true},
		{"unsupported file", &fakeParser{fail: codes.InvalidArgument}, true},
		{"nothing extractable", &fakeParser{fail: codes.FailedPrecondition}, true},
		{"transfer corrupted", &fakeParser{fail: codes.DataLoss}, false},
		{"parser crashed", &fakeParser{fail: codes.Internal}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, doc := newParseFixture(t, tc.parser)
			err := svc.parseStage(context.Background(), doc)
			if err == nil {
				t.Fatal("want an error")
			}
			if got := isPermanent(err); got != tc.permanent {
				t.Fatalf("permanent = %v, want %v (%v)", got, tc.permanent, err)
			}
		})
	}
}

func TestParseStage_MissingFileIsPermanent(t *testing.T) {
	svc, _, doc := newParseFixture(t, &fakeParser{total: 1})
	doc.FilePath = filepath.Join(t.TempDir(), "gone.txt")
	if err := svc.parseStage(context.Background(), doc); err == nil || !isPermanent(err) {
		t.Fatalf("a missing file must fail at once, got %v", err)
	}
}

func TestRunStages_StopsWhenOldChunksCannotBeCleared(t *testing.T) {
	p := &fakeParser{batches: [][]string{{"a"}}, total: 1}
	svc, stored, doc := newParseFixture(t, p)
	stored.failDel = errors.New("db down")
	if err := svc.runStages(context.Background(), doc); err == nil {
		t.Fatal("want an error")
	}
	if p.gotData != 0 || len(stored.chunks) != 0 {
		t.Fatal("parsing must not start while old chunks may remain")
	}
}

// queueRepo records the outcome a worker writes for a claimed document.
type queueRepo struct {
	repository.DocumentRepository
	mu       sync.Mutex
	claims   []*models.Document
	outcome  string
	message  string
	wait     time.Duration
	renewOK  bool
	renewals int
	exists   bool
}

func (r *queueRepo) ClaimNext(context.Context, time.Duration, int) (*models.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.claims) == 0 {
		return nil, repository.ErrNotFound
	}
	d := r.claims[0]
	r.claims = r.claims[1:]
	return d, nil
}

func (r *queueRepo) RenewLease(context.Context, string, string, time.Duration) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.renewals++
	return r.renewOK, nil
}

func (r *queueRepo) set(outcome, msg string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.outcome, r.message = outcome, msg
	return nil
}

func (r *queueRepo) FailIngest(_ context.Context, _, _, msg string) error {
	return r.set("failed", msg)
}
func (r *queueRepo) ReleaseIngest(context.Context, string, string) error {
	return r.set("released", "")
}
func (r *queueRepo) RetryIngest(_ context.Context, _, _ string, wait time.Duration, msg string) error {
	r.wait = wait
	return r.set("retry", msg)
}

func (r *queueRepo) GetByID(_ context.Context, id string) (*models.Document, error) {
	if !r.exists {
		return nil, repository.ErrNotFound
	}
	return &models.Document{ID: id}, nil
}

func (r *queueRepo) result() (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.outcome, r.message
}

func newQueueService(t *testing.T, repo *queueRepo) (*DocumentService, *storedChunks) {
	t.Helper()
	cfg := &config.Config{}
	cfg.Storage.UploadDir = t.TempDir()
	chunks := &storedChunks{}
	svc := NewDocumentService(repo, chunks, &fakeKBRepo{}, nil, nil, nil,
		map[llm.Provider]llm.Client{}, fakeUserKeys{}, cfg)
	return svc, chunks
}

var testOpts = IngestOptions{Workers: 1, Lease: 40 * time.Millisecond, Poll: 10 * time.Millisecond}

func TestRunClaimed_Outcomes(t *testing.T) {
	transient := errors.New("embedding service timed out")
	cases := []struct {
		name     string
		attempts int
		err      error
		want     string
		wantMsg  string
		wantWait time.Duration
	}{
		{"success", 1, nil, "", "", 0},
		{"transient, first attempt", 1, transient, "retry", "Retrying: embedding service timed out", ingestRetryBase},
		{"transient, second attempt", 2, transient, "retry", "Retrying: embedding service timed out", 2 * ingestRetryBase},
		{"transient, last attempt", ingestMaxAttempts, transient, "failed", "embedding service timed out", 0},
		{"permanent", 1, permanent(errors.New("unsupported")), "failed", "unsupported", 0},
		{"key rejected", 1, ErrEmbeddingKeyRejected, "failed", ErrEmbeddingKeyRejected.Error(), 0},
		{"parser rejected file", 1, &DocReaderError{Code: codes.InvalidArgument, Msg: "bad"}, "failed", "", 0},
		{"lease lost on write", 1, repository.ErrLeaseLost, "", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &queueRepo{renewOK: true, exists: true}
			svc, _ := newQueueService(t, repo)
			ran := false
			svc.process = func(ctx context.Context, d *models.Document) error {
				ran = true
				if embeddingKeyFrom(ctx) != "key-of-A" {
					t.Error("the pipeline must run with the owner's keys")
				}
				return tc.err
			}
			doc := &models.Document{ID: "d1", UserID: "A", LeaseToken: "tok", Attempts: tc.attempts}
			svc.runClaimed(context.Background(), doc, testOpts)
			got, msg := repo.result()
			if !ran || got != tc.want {
				t.Fatalf("outcome %q (ran=%v), want %q", got, ran, tc.want)
			}
			if tc.wantMsg != "" && msg != tc.wantMsg {
				t.Fatalf("message %q, want %q", msg, tc.wantMsg)
			}
			if repo.wait != tc.wantWait {
				t.Fatalf("retry wait %s, want %s", repo.wait, tc.wantWait)
			}
		})
	}
}

func TestRunClaimed_GivesUpAfterRepeatedCrashes(t *testing.T) {
	repo := &queueRepo{renewOK: true}
	svc, _ := newQueueService(t, repo)
	svc.process = func(context.Context, *models.Document) error {
		t.Error("a document past its attempts must not run again")
		return nil
	}
	doc := &models.Document{ID: "d1", UserID: "A", Attempts: ingestMaxAttempts + 1, ErrorMessage: "Retrying: boom"}
	svc.runClaimed(context.Background(), doc, testOpts)
	if got, msg := repo.result(); got != "failed" || msg != "Gave up after 3 attempts: boom" {
		t.Fatalf("got %q %q", got, msg)
	}
}

func TestRunClaimed_LostLeaseStopsWorkAndCleansUpDeletedDocument(t *testing.T) {
	repo := &queueRepo{renewOK: false, exists: false}
	svc, chunks := newQueueService(t, repo)
	stopped := make(chan struct{})
	svc.process = func(ctx context.Context, _ *models.Document) error {
		select {
		case <-ctx.Done():
			close(stopped)
			return ctx.Err()
		case <-time.After(2 * time.Second):
			return errors.New("work was not cancelled")
		}
	}
	svc.runClaimed(context.Background(), &models.Document{ID: "d1", UserID: "A", Attempts: 1}, testOpts)
	select {
	case <-stopped:
	default:
		t.Fatal("losing the lease must cancel the work")
	}
	if got, _ := repo.result(); got != "" {
		t.Fatalf("a worker without the lease must write no outcome, wrote %q", got)
	}
	if chunks.purged != 1 {
		t.Fatalf("a deleted document's data must be cleared, purges=%d", chunks.purged)
	}
}

func TestRunClaimed_ShutdownHandsDocumentBack(t *testing.T) {
	repo := &queueRepo{renewOK: true, exists: true}
	svc, _ := newQueueService(t, repo)
	shutdown, stop := context.WithCancel(context.Background())
	svc.process = func(ctx context.Context, _ *models.Document) error {
		stop()
		<-ctx.Done()
		return ctx.Err()
	}
	svc.runClaimed(shutdown, &models.Document{ID: "d1", UserID: "A", Attempts: 1}, testOpts)
	if got, _ := repo.result(); got != "released" {
		t.Fatalf("outcome %q, want released", got)
	}
}

func TestRunClaimed_RenewsLeaseWhileWorking(t *testing.T) {
	repo := &queueRepo{renewOK: true, exists: true}
	svc, _ := newQueueService(t, repo)
	svc.process = func(context.Context, *models.Document) error {
		time.Sleep(5 * testOpts.Lease / 4) // a few renew intervals
		return nil
	}
	svc.runClaimed(context.Background(), &models.Document{ID: "d1", UserID: "A", Attempts: 1}, testOpts)
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if repo.renewals < 2 {
		t.Fatalf("lease renewed %d time(s), want at least 2", repo.renewals)
	}
}

func TestStartIngest_ProcessesQueueAndStops(t *testing.T) {
	repo := &queueRepo{renewOK: true, exists: true, claims: []*models.Document{
		{ID: "d1", UserID: "A", Attempts: 1}, {ID: "d2", UserID: "B", Attempts: 1},
	}}
	svc, _ := newQueueService(t, repo)
	var mu sync.Mutex
	var done []string
	all := make(chan struct{})
	svc.process = func(_ context.Context, d *models.Document) error {
		mu.Lock()
		defer mu.Unlock()
		done = append(done, d.ID)
		if len(done) == 2 {
			close(all)
		}
		return nil
	}
	stop := svc.StartIngest(testOpts)
	select {
	case <-all:
	case <-time.After(2 * time.Second):
		t.Fatalf("processed %v, want both queued documents", done)
	}
	finished := make(chan struct{})
	go func() { stop(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("stop must return once workers exit")
	}

	// After stop, wake must not block even with no worker listening.
	for i := 0; i < 10; i++ {
		svc.wake()
	}
}
