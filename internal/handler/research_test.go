package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

type fakeSearchProvider struct{ id, name string }

func (f fakeSearchProvider) ID() string   { return f.id }
func (f fakeSearchProvider) Name() string { return f.name }
func (f fakeSearchProvider) Search(ctx context.Context, q string, o websearch.Options) ([]websearch.Result, error) {
	return nil, nil
}

func researchRouter(reg *websearch.Registry) *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewResearchHandler(nil, nil, reg)
	r := gin.New()
	r.GET("/providers", h.Providers)
	r.POST("/chat", h.Chat)
	return r
}

func TestProviders_ListsConfigured(t *testing.T) {
	r := researchRouter(websearch.NewRegistryFrom("", fakeSearchProvider{"brave", "Brave"}))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/providers", nil))
	if w.Code != 200 {
		t.Fatalf("code %d", w.Code)
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"providers":[{"id":"brave","name":"Brave"}]}` {
		t.Fatalf("body %s", got)
	}
}

func TestProviders_EmptyRegistry(t *testing.T) {
	r := researchRouter(websearch.NewRegistryFrom(""))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/providers", nil))
	if got := strings.TrimSpace(w.Body.String()); got != `{"providers":[]}` {
		t.Fatalf("body %s", got)
	}
}

func TestChat_NoWebSearch503(t *testing.T) {
	r := researchRouter(websearch.NewRegistryFrom(""))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(`{"query":"what is go"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != 503 {
		t.Fatalf("code %d", w.Code)
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"error":"Web search isn't configured on this server"}` {
		t.Fatalf("body %s", got)
	}
}
