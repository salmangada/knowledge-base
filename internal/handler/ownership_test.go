package handler

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
)

type ownDocRepo struct {
	repository.DocumentRepository
	mu      sync.Mutex
	docs    map[string]*models.Document
	deleted int
}

func (r *ownDocRepo) GetByID(_ context.Context, id string) (*models.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.docs[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	c := *d
	return &c, nil
}
func (r *ownDocRepo) ListByKnowledgeBase(context.Context, string, int, int) ([]*models.Document, int64, error) {
	return nil, 0, nil
}
func (r *ownDocRepo) Delete(context.Context, string) error { r.deleted++; return nil }

// ResumeIf differs from SetStatusIf only in what the SQL keeps (stage,
// chunks, trace), which this fake does not reset either.
func (r *ownDocRepo) ResumeIf(ctx context.Context, id string, from []models.DocumentStatus, to models.DocumentStatus) (bool, error) {
	return r.SetStatusIf(ctx, id, from, to)
}

func (r *ownDocRepo) SetStatusIf(_ context.Context, id string, from []models.DocumentStatus, to models.DocumentStatus) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.docs[id]
	for _, f := range from {
		if d.Status == f {
			d.Status = to
			return true, nil
		}
	}
	return false, nil
}
func (r *ownDocRepo) ListByUserAndStatus(context.Context, string, string, models.DocumentStatus) ([]*models.Document, error) {
	return nil, nil
}

type ownChunkRepo struct {
	repository.ChunkRepository
	deleted int
	listed  int
}

func (r *ownChunkRepo) DeleteByDocumentID(context.Context, string) error { r.deleted++; return nil }
func (r *ownChunkRepo) ListByDocumentID(context.Context, string) ([]*models.Chunk, error) {
	r.listed++
	return nil, nil
}

type ownKBRepo struct {
	repository.KnowledgeBaseRepository
	kbs     map[string]*models.KnowledgeBase
	updated int
	deleted int
}

func (r *ownKBRepo) GetByID(_ context.Context, id string) (*models.KnowledgeBase, error) {
	kb, ok := r.kbs[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	c := *kb
	return &c, nil
}
func (r *ownKBRepo) Update(context.Context, *models.KnowledgeBase) error  { r.updated++; return nil }
func (r *ownKBRepo) Delete(context.Context, string) error                 { r.deleted++; return nil }
func (r *ownKBRepo) IncrementDocCount(context.Context, string, int) error { return nil }

type ownProfileRepo struct {
	repository.ResumeProfileRepository
}

func (ownProfileRepo) GetByDocumentID(_ context.Context, docID string) (*models.ResumeProfile, error) {
	return &models.ResumeProfile{DocumentID: docID, KnowledgeBaseID: "kbA"}, nil
}
func (ownProfileRepo) ListByKnowledgeBaseID(context.Context, string) ([]*models.ResumeProfile, error) {
	return nil, nil
}

func doReq(r *gin.Engine, method, path string, body []byte, ctype string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	r.ServeHTTP(w, req)
	return w
}

func TestOwnership_OtherUser404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	docs := &ownDocRepo{docs: map[string]*models.Document{
		"dA": {ID: "dA", UserID: "A", KnowledgeBaseID: "kbA", Status: models.DocStatusAwaitingKey},
	}}
	chunks := &ownChunkRepo{}
	kbRepo := &ownKBRepo{kbs: map[string]*models.KnowledgeBase{
		"kbA": {ID: "kbA", UserID: "A", Type: "resume"},
	}}
	cfg := &config.Config{}
	cfg.Storage.UploadDir = dir
	keys := &fakeKeys{ready: service.Readiness{Embedding: true}}
	docSvc := service.NewDocumentService(docs, chunks, kbRepo, nil, nil, nil, nil, nil,
		map[llm.Provider]llm.Client{}, keys, cfg)
	dh := NewDocumentHandler(docSvc)
	kh := NewKnowledgeBaseHandler(kbRepo, ownProfileRepo{}, docSvc)

	// The caller is user B; everything belongs to user A.
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userID", "B") })
	r.POST("/knowledge-bases/:id/documents", dh.Upload)
	r.GET("/knowledge-bases/:id/documents", dh.List)
	r.GET("/knowledge-bases/:id", kh.Get)
	r.PUT("/knowledge-bases/:id", kh.Update)
	r.DELETE("/knowledge-bases/:id", kh.Delete)
	r.GET("/knowledge-bases/:id/profiles", kh.ListProfiles)
	r.GET("/documents/:id", dh.Get)
	r.GET("/documents/:id/chunks", dh.GetChunks)
	r.GET("/documents/:id/profile", kh.GetDocumentProfile)
	r.DELETE("/documents/:id", dh.Delete)
	r.POST("/documents/:id/process", dh.Process)
	r.POST("/documents/:id/pause", dh.Pause)
	r.POST("/documents/:id/start-over", dh.StartOver)
	r.POST("/documents/:id/resummarize", dh.Resummarize)
	r.GET("/documents/:id/overview", dh.Overview)
	r.GET("/documents/:id/file", dh.File)

	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "a.txt")
	fw.Write([]byte("hello"))
	mw.Close()

	cases := []struct {
		name, method, path string
		body               []byte
		ctype              string
	}{
		{"upload", "POST", "/knowledge-bases/kbA/documents", mp.Bytes(), mw.FormDataContentType()},
		{"list", "GET", "/knowledge-bases/kbA/documents", nil, ""},
		{"get doc", "GET", "/documents/dA", nil, ""},
		{"chunks", "GET", "/documents/dA/chunks", nil, ""},
		{"doc profile", "GET", "/documents/dA/profile", nil, ""},
		{"delete doc", "DELETE", "/documents/dA", nil, ""},
		{"process", "POST", "/documents/dA/process", nil, ""},
		{"pause", "POST", "/documents/dA/pause", nil, ""},
		{"start over", "POST", "/documents/dA/start-over", nil, ""},
		{"resummarize", "POST", "/documents/dA/resummarize", nil, ""},
		{"overview", "GET", "/documents/dA/overview", nil, ""},
		{"file", "GET", "/documents/dA/file", nil, ""},
		{"get kb", "GET", "/knowledge-bases/kbA", nil, ""},
		{"update kb", "PUT", "/knowledge-bases/kbA", []byte(`{"name":"x"}`), "application/json"},
		{"delete kb", "DELETE", "/knowledge-bases/kbA", nil, ""},
		{"kb profiles", "GET", "/knowledge-bases/kbA/profiles", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doReq(r, tc.method, tc.path, tc.body, tc.ctype)
			if w.Code != http.StatusNotFound {
				t.Fatalf("code %d body %s, want 404", w.Code, w.Body.String())
			}
		})
	}

	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a file was written for a foreign KB: %d entries", len(entries))
	}
	if docs.deleted != 0 || chunks.deleted != 0 || chunks.listed != 0 {
		t.Fatalf("side effects on mismatch: docs.deleted=%d chunks.deleted=%d chunks.listed=%d", docs.deleted, chunks.deleted, chunks.listed)
	}
	if kbRepo.updated != 0 || kbRepo.deleted != 0 {
		t.Fatalf("kb side effects: updated=%d deleted=%d", kbRepo.updated, kbRepo.deleted)
	}
	if docs.docs["dA"].Status != models.DocStatusAwaitingKey {
		t.Fatal("document status changed")
	}
}

func TestProcessRoutes_StatusCodes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	docs := &ownDocRepo{docs: map[string]*models.Document{
		"d1": {ID: "d1", UserID: "A", KnowledgeBaseID: "kbA", Status: models.DocStatusReady},
	}}
	keys := &fakeKeys{ready: service.Readiness{}}
	kbRepo := &ownKBRepo{kbs: map[string]*models.KnowledgeBase{"kbA": {ID: "kbA", UserID: "A"}}}
	svc := service.NewDocumentService(docs, &ownChunkRepo{}, kbRepo, nil, nil, nil, nil, nil,
		map[llm.Provider]llm.Client{}, keys, &config.Config{})
	dh := NewDocumentHandler(svc)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userID", "A") })
	r.POST("/documents/process-pending", dh.ProcessPending)
	r.POST("/documents/:id/process", dh.Process)

	wantError(t, doReq(r, "POST", "/documents/d1/process", nil, ""), "Add your embedding key in Settings")
	wantError(t, doReq(r, "POST", "/documents/process-pending", []byte(`{}`), "application/json"), "Add your embedding key in Settings")

	keys.ready = service.Readiness{Embedding: true}
	w := doReq(r, "POST", "/documents/d1/process", nil, "")
	if w.Code != http.StatusConflict {
		t.Fatalf("ready doc: %d %s, want 409", w.Code, w.Body.String())
	}
	w = doReq(r, "POST", "/documents/process-pending", []byte(`{}`), "application/json")
	if w.Code != http.StatusOK || w.Body.String() != `{"started":0}` {
		t.Fatalf("pending: %d %s", w.Code, w.Body.String())
	}
	w = doReq(r, "POST", "/documents/process-pending", []byte(`{"knowledge_base_id":"other"}`), "application/json")
	if w.Code != http.StatusNotFound {
		t.Fatalf("foreign kb: %d", w.Code)
	}
}
