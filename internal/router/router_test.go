package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/handler"
)

func TestResearchAndSettingsTestRequireAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := NewRouter("secret", Options{MaxBodyBytes: 1 << 20, MaxUploadBytes: 1 << 20}, nil, nil, nil, nil, nil, &handler.ResearchHandler{}, &handler.SettingsHandler{}, nil, nil, nil, nil)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/research/providers"},
		{http.MethodPost, "/api/v1/research/chat"},
		{http.MethodPost, "/api/v1/settings/test"},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(c.method, c.path, strings.NewReader("{}")))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", c.method, c.path, w.Code)
		}
	}
}
