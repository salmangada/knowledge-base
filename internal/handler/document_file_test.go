package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// fileRouter serves GET /documents/:id/file to user A, who owns every
// document but "foreign". Each document's file holds its content.
func fileRouter(t *testing.T, files map[string]string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	docs := &ownDocRepo{docs: map[string]*models.Document{}}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		docs.docs[name] = &models.Document{ID: name, UserID: "A", FileName: name, FilePath: path}
	}
	docs.docs["foreign"] = &models.Document{ID: "foreign", UserID: "B", FileName: "b.pdf", FilePath: filepath.Join(dir, "guide.pdf")}
	docs.docs["gone"] = &models.Document{ID: "gone", UserID: "A", FileName: "gone.pdf", FilePath: filepath.Join(dir, "missing.pdf")}
	svc := service.NewDocumentService(docs, &ownChunkRepo{}, &ownKBRepo{}, nil, nil, nil, nil, nil,
		map[llm.Provider]llm.Client{}, &fakeKeys{}, &config.Config{})
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userID", "A") })
	r.GET("/documents/:id/file", NewDocumentHandler(svc).File)
	return r
}

func TestDocumentFile_PDFIsShownInline(t *testing.T) {
	r := fileRouter(t, map[string]string{"guide.pdf": "%PDF-1.7 body"})
	w := doReq(r, "GET", "/documents/guide.pdf/file", nil, "")
	h := w.Header()
	if w.Code != http.StatusOK || w.Body.String() != "%PDF-1.7 body" {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
	if h.Get("Content-Type") != "application/pdf" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Disposition") != `inline; filename=guide.pdf` || h.Get("Cache-Control") != "private, no-store" {
		t.Errorf("headers = %v", h)
	}
}

func TestDocumentFile_OtherTypesAreOnlyDownloaded(t *testing.T) {
	const page = "<script>alert(1)</script>"
	r := fileRouter(t, map[string]string{"page.html": page, "fake.PDF.html": page, "pic.svg": page, `a"b é.txt`: "x"})
	for _, name := range []string{"page.html", "fake.PDF.html", "pic.svg", "a%22b%20%C3%A9.txt"} {
		w := doReq(r, "GET", "/documents/"+name+"/file", nil, "")
		h := w.Header()
		if w.Code != http.StatusOK || h.Get("Content-Type") != "application/octet-stream" || h.Get("X-Content-Type-Options") != "nosniff" ||
			len(h.Get("Content-Disposition")) < 11 || h.Get("Content-Disposition")[:11] != "attachment;" {
			t.Errorf("%s: code %d, headers %v", name, w.Code, h)
		}
	}
}

func TestDocumentFile_ServesByteRanges(t *testing.T) {
	r := fileRouter(t, map[string]string{"guide.pdf": "0123456789"})
	req := httptest.NewRequest("GET", "/documents/guide.pdf/file", nil)
	req.Header.Set("Range", "bytes=2-5")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent || w.Body.String() != "2345" {
		t.Fatalf("got %d %q, want the asked bytes only", w.Code, w.Body.String())
	}
}

func TestDocumentFile_MissingAndForeignAre404(t *testing.T) {
	r := fileRouter(t, map[string]string{"guide.pdf": "secret"})
	for _, id := range []string{"foreign", "gone", "unknown"} {
		if w := doReq(r, "GET", "/documents/"+id+"/file", nil, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s: code %d body %q, want 404", id, w.Code, w.Body.String())
		}
	}
}
