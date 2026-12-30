package service

// End-to-end ingest against real Postgres and Qdrant. Runs when
// TEST_DATABASE_URL and TEST_QDRANT_ADDR are set; skipped otherwise.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/panjf2000/ants/v2"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
	"github.com/salman/knowledge-base/migrations"
)

// migratedDB opens TEST_DATABASE_URL in a throwaway schema with every
// migration applied.
func migratedDB(t *testing.T) *sqlx.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "ingest_" + hex.EncodeToString(b)
	admin, err := sqlx.Connect("postgres", url)
	if err != nil {
		t.Fatal(err)
	}
	// Extensions go in public: one created inside a throwaway schema would
	// vanish when that schema is dropped (see the repository test helper).
	if _, err := admin.Exec(`CREATE EXTENSION IF NOT EXISTS "uuid-ossp" WITH SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP SCHEMA IF EXISTS ` + schema + ` CASCADE`)
		admin.Close()
	})
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	db, err := sqlx.Connect("postgres", url+sep+"search_path="+schema+",public")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	entries, err := fs.ReadDir(migrations.UpFS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".up.sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, f := range files {
		sql, err := fs.ReadFile(migrations.UpFS, f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(sql)); err != nil {
			t.Fatalf("migration %s: %v", f, err)
		}
	}
	return db
}

// fakeEmbeddings is an OpenAI-compatible /embeddings endpoint that returns
// 4-dimensional vectors. While failing is set, requests past the first
// allow ones fail with 500.
type fakeEmbeddings struct {
	mu       sync.Mutex
	requests int
	texts    int
	failing  bool
	allow    int
}

func (f *fakeEmbeddings) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input []string `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.requests++
	fail := f.failing && f.requests > f.allow
	if !fail {
		f.texts += len(req.Input)
	}
	f.mu.Unlock()
	if fail {
		http.Error(w, `{"error":{"message":"overloaded","type":"server_error"}}`, http.StatusInternalServerError)
		return
	}
	type item struct {
		Object    string    `json:"object"`
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}
	out := struct {
		Object string `json:"object"`
		Data   []item `json:"data"`
		Model  string `json:"model"`
	}{Object: "list", Model: "fake"}
	for i := range req.Input {
		out.Data = append(out.Data, item{Object: "embedding", Index: i, Embedding: []float32{1, float32(i%7) / 7, 0.5, 0.25}})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakeEmbeddings) reset(failing bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests, f.texts, f.failing = 0, 0, failing
}

func (f *fakeEmbeddings) embeddedTexts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.texts
}

func testQdrant(t *testing.T) *vectorstore.QdrantStore {
	t.Helper()
	addr := os.Getenv("TEST_QDRANT_ADDR")
	if addr == "" {
		t.Skip("TEST_QDRANT_ADDR not set")
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	q, err := vectorstore.NewQdrantStore(host, port, "ingest_"+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close() })
	return q
}

// A document interrupted during embedding resumes on retry: it is not
// parsed again, and only the chunks without vectors are embedded.
func TestIngestE2E_ResumesInterruptedEmbedding(t *testing.T) {
	t.Run("queue retry", func(t *testing.T) { testResumesInterruptedEmbedding(t, false) })
	// Out of attempts, then retried by the user: it must continue too, never
	// parse or generate questions again.
	t.Run("user retry after failure", func(t *testing.T) { testResumesInterruptedEmbedding(t, true) })
}

func testResumesInterruptedEmbedding(t *testing.T, userRetry bool) {
	// One quick in-call retry: the fake keeps failing, so the attempt fails.
	defer func(w []time.Duration) { embedRetryWaits = w }(embedRetryWaits)
	embedRetryWaits = []time.Duration{time.Millisecond}
	db := migratedDB(t)
	q := testQdrant(t)
	ctx := context.Background()

	const nChunks = 2*embedPageSize + embedPageSize/4 // three embed pages, the last a quarter full
	var batches [][]string
	for i := 0; i < nChunks; i += 100 {
		var b []string
		for j := i; j < min(i+100, nChunks); j++ {
			b = append(b, fmt.Sprintf("chunk number %d", j))
		}
		batches = append(batches, b)
	}
	parser := &fakeParser{batches: batches, total: nChunks}
	reader := startFakeParser(t, parser)

	// Batches of 50: a page takes embedPageSize/50 requests. Fail after
	// that many: the first page is stored, the second is not.
	emb := &fakeEmbeddings{allow: embedPageSize / 50}
	emb.reset(true)
	srv := httptest.NewServer(emb)
	defer srv.Close()
	pool, err := ants.NewPool(1) // one request at a time, so the failure point is exact
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Release()
	embedding := NewEmbeddingService(EmbeddingConfig{
		Provider: EmbeddingProviderOpenAICompatible, BaseURL: srv.URL, Model: "fake",
		Dimension: 4, BatchSize: 50, Pool: pool, NeedsKey: true,
	})

	docRepo := repository.NewDocumentRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)
	kbID := uuid.NewString()
	if _, err := db.Exec(`INSERT INTO knowledge_bases (id, user_id, name) VALUES ($1, 'A', 'kb')`, kbID); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 2<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	doc := &models.Document{
		ID: uuid.NewString(), KnowledgeBaseID: kbID, UserID: "A", Title: "Big", FileName: "big.txt",
		FileType: "txt", FilePath: path, FileSize: 2 << 20, Status: models.DocStatusPending,
	}
	if err := docRepo.Create(ctx, doc); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.DeleteByDocumentID(context.Background(), 4, doc.ID) })

	cfg := &config.Config{}
	cfg.Storage.UploadDir = dir
	cfg.KnowledgeBase.ChunkSize = 500
	svc := NewDocumentService(docRepo, chunkRepo, kbRepo, nil, reader, embedding, q, nil,
		map[llm.Provider]llm.Client{}, fakeUserKeys{ready: Readiness{Embedding: true}}, cfg)
	opts := IngestOptions{Workers: 1, Lease: time.Minute}

	// Attempt 1: parsed, then embedding fails on the second page.
	claimed, err := docRepo.ClaimNext(ctx, opts.Lease, 0)
	if err != nil {
		t.Fatal(err)
	}
	svc.runClaimed(ctx, claimed, opts)

	after1, err := docRepo.GetByID(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after1.Status != models.DocStatusPending || after1.Stage != models.StageEnriched || after1.Attempts != 1 {
		t.Fatalf("after a transient failure: status %s stage %q attempts %d, want pending/enriched/1 (%s)",
			after1.Status, after1.Stage, after1.Attempts, after1.ErrorMessage)
	}
	if !strings.HasPrefix(after1.ErrorMessage, retryPrefix) {
		t.Fatalf("message %q must say it will retry", after1.ErrorMessage)
	}
	var embedded int
	if err := db.Get(&embedded, `SELECT COUNT(*) FROM chunks WHERE document_id = $1 AND embedded`, doc.ID); err != nil {
		t.Fatal(err)
	}
	if embedded != embedPageSize {
		t.Fatalf("%d chunks marked embedded after attempt 1, want %d", embedded, embedPageSize)
	}
	if _, err := docRepo.ClaimNext(ctx, opts.Lease, 0); err != repository.ErrNotFound {
		t.Fatalf("a document waiting for its retry must not be claimed: %v", err)
	}

	// Attempt 2, once the retry is due; or, after the document ran out of
	// attempts, when the user retries it.
	emb.reset(false)
	if userRetry {
		if _, err := db.Exec(`UPDATE documents SET status = 'failed', error_message = 'Gave up after 3 attempts' WHERE id = $1`, doc.ID); err != nil {
			t.Fatal(err)
		}
		retried, err := svc.Process(ctx, "A", doc.ID)
		if err != nil {
			t.Fatal(err)
		}
		if retried.Stage != models.StageEnriched {
			t.Fatalf("a retried document must keep its stage, got %q", retried.Stage)
		}
	} else if _, err := db.Exec(`UPDATE documents SET next_attempt_at = now() WHERE id = $1`, doc.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err = docRepo.ClaimNext(ctx, opts.Lease, 0)
	if err != nil {
		t.Fatal(err)
	}
	svc.runClaimed(ctx, claimed, opts)

	final, err := docRepo.GetByID(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final.Status != models.DocStatusReady || final.ChunkCount != nChunks || final.ErrorMessage != "" {
		t.Fatalf("final: status %s, %d chunks, message %q", final.Status, final.ChunkCount, final.ErrorMessage)
	}
	if parser.calls != 1 {
		t.Fatalf("parsed %d times, want 1: the retry must resume after parsing", parser.calls)
	}
	if got := emb.embeddedTexts(); got != nChunks-embedPageSize {
		t.Fatalf("attempt 2 embedded %d chunks, want only the %d missing", got, nChunks-embedPageSize)
	}
	kb, err := kbRepo.GetByID(ctx, kbID)
	if err != nil {
		t.Fatal(err)
	}
	if kb.DocCount != 1 {
		t.Fatalf("knowledge base doc count %d, want 1", kb.DocCount)
	}

	chunks, err := chunkRepo.ListByDocumentID(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(chunks))
	for i, c := range chunks {
		ids[i] = c.ID
		if c.ChunkIndex != i || !c.Embedded {
			t.Fatalf("chunk %d: index %d embedded %v", i, c.ChunkIndex, c.Embedded)
		}
	}
	vectors, err := q.GetVectors(ctx, 4, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != nChunks {
		t.Fatalf("%d vectors in Qdrant, want %d", len(vectors), nChunks)
	}

	// The trace records both attempts, in order: the failed embed of the
	// first, then the second resuming at embed. No model is set, so
	// questions are skipped; summaries are off.
	ov, err := svc.Overview(ctx, "A", doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, st := range ov.Trace {
		got = append(got, fmt.Sprintf("%s:%s:%d", st.Stage, st.Status, st.Attempt))
	}
	want := []string{"parse:ok:1", "questions:skipped:1", "embed:failed:1", "embed:ok:2", "finalize:ok:2"}
	if userRetry { // the user's retry gives it a fresh set of attempts
		want = []string{"parse:ok:1", "questions:skipped:1", "embed:failed:1", "embed:ok:1", "finalize:ok:1"}
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("trace %v, want %v", got, want)
	}
	if ov.Trace[0].Detail["chunks"] != float64(nChunks) || ov.Trace[2].Error == "" {
		t.Fatalf("parse detail %v, failed embed error %q", ov.Trace[0].Detail, ov.Trace[2].Error)
	}
	if d := ov.Trace[3].Detail; d["chunks"] != float64(nChunks-embedPageSize) || d["calls"] != float64((nChunks-embedPageSize+49)/50) {
		t.Fatalf("resumed embed detail %v: want %d chunks in %d calls", d, nChunks-embedPageSize, (nChunks-embedPageSize+49)/50)
	}
	if d := ov.Trace[3].Detail; d["total"] != float64(nChunks) || d["already_embedded"] != float64(embedPageSize) {
		t.Fatalf("resumed embed detail %v: want the document's %d chunks, %d of them embedded before", d, nChunks, embedPageSize)
	}
	if ov.Progress.Total != nChunks || ov.Progress.Embedded != nChunks {
		t.Fatalf("progress %+v, want %d of %d embedded", ov.Progress, nChunks, nChunks)
	}

	// The viewer pages through the chunks and can filter them.
	page, total, err := svc.ChunkPage(ctx, "A", doc.ID, "", 50, 20)
	if err != nil || total != nChunks || len(page) != 20 || page[0].ChunkIndex != 50 {
		t.Fatalf("page: %v, total %d, %d chunks", err, total, len(page))
	}
	page, total, err = svc.ChunkPage(ctx, "A", doc.ID, "NUMBER 7", 0, 200)
	if err != nil || total == 0 || !strings.Contains(page[0].Content, "number 7") {
		t.Fatalf("filtered page: %v, total %d", err, total)
	}
	if _, total, _ = svc.ChunkPage(ctx, "A", doc.ID, "100%_", 0, 10); total != 0 {
		t.Fatalf("%% and _ must match literally, got %d chunks", total)
	}

	// Search hydrates the text from Postgres.
	hits, err := q.Search(ctx, 4, []float32{1, 0, 0.5, 0.25}, 3, 0.1, kbID)
	if err != nil || len(hits) == 0 {
		t.Fatalf("search: %v (%d hits)", err, len(hits))
	}
	searchable, err := chunkRepo.ListSearchableByIDs(ctx, []string{hits[0].ChunkID})
	if err != nil || len(searchable) != 1 || !strings.HasPrefix(searchable[0].Content, "chunk number") {
		t.Fatalf("hydrate: %v %+v", err, searchable)
	}
}
