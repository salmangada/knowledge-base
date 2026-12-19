package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/trace"
)

func TestRequestID_PutsIDInContextAndHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestID())
	var seen string
	r.GET("/x", func(c *gin.Context) { seen = trace.ID(c.Request.Context()) })

	for _, tc := range []struct{ in, want string }{
		{"client-id_1.2", "client-id_1.2"}, // well formed: adopted
		{"bad id\n<script>", ""},           // malformed: replaced
		{"", ""},                           // missing: generated
	} {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		if tc.in != "" {
			req.Header.Set(RequestIDHeader, tc.in)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		got := w.Header().Get(RequestIDHeader)
		if got == "" || got != seen {
			t.Fatalf("in %q: header %q must equal context ID %q", tc.in, got, seen)
		}
		if tc.want != "" && got != tc.want {
			t.Fatalf("in %q: want adopted ID, got %q", tc.in, got)
		}
		if tc.want == "" && !trace.Valid(got) || got == tc.in && tc.want == "" {
			t.Fatalf("in %q: want a fresh valid ID, got %q", tc.in, got)
		}
	}
}
