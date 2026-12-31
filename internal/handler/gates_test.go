package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/service"
)

func postJSON(r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func authed() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userID", "u1") })
	return r
}

func wantError(t *testing.T, w *httptest.ResponseRecorder, msg string) {
	t.Helper()
	if w.Code != 400 || strings.TrimSpace(w.Body.String()) != `{"error":"`+msg+`"}` {
		t.Fatalf("code %d body %s, want 400 %q", w.Code, w.Body.String(), msg)
	}
}

func TestChat_RequiresEmbeddingThenModel(t *testing.T) {
	r := authed()
	keys := &fakeKeys{ready: service.Readiness{Model: true}}
	r.POST("/chat/:session_id", NewChatHandler(nil, keys).Chat)
	wantError(t, postJSON(r, "/chat/s1", `{"query":"hi"}`), "Add your embedding key in Settings")

	keys.ready = service.Readiness{Embedding: true}
	wantError(t, postJSON(r, "/chat/s1", `{"query":"hi"}`), "Add a model key in Settings")
}

func TestSearch_RequiresEmbeddingKey(t *testing.T) {
	r := authed()
	r.POST("/search", NewSearchHandler(nil, nil, &fakeKeys{}).Search)
	wantError(t, postJSON(r, "/search", `{"query":"q","knowledge_base_ids":["k"]}`), "Add your embedding key in Settings")
}

func TestDeepResearch_GatesBySourcesMode(t *testing.T) {
	cases := []struct {
		name  string
		mode  string
		ready service.Readiness
		want  string
	}{
		{"kb needs embedding", "kb", service.Readiness{PersonalModel: true, Search: true}, "Add your embedding key in Settings"},
		{"web needs search", "web", service.Readiness{PersonalModel: true, Embedding: true}, "Add a search key in Settings"},
		{"default is web", "", service.Readiness{PersonalModel: true, Embedding: true}, "Add a search key in Settings"},
		{"both needs embedding", "both", service.Readiness{PersonalModel: true, Search: true}, "Add your embedding key in Settings"},
		{"both needs search", "both", service.Readiness{PersonalModel: true, Embedding: true}, "Add a search key in Settings"},
		{"needs personal model", "kb", service.Readiness{Embedding: true, Model: true}, "Deep research uses your own API key. Add one in Settings."},
	}
	for _, c := range cases {
		r := authed()
		h := &DeepResearchHandler{svc: &fakeDRService{}, settingsSvc: &fakeKeys{ready: c.ready}}
		r.POST("/reports", h.Create)
		wantError(t, postJSON(r, "/reports", `{"query":"a long enough query","sources_mode":"`+c.mode+`"}`), c.want)
	}
}

func TestEval_SyncAndJobRequireEmbeddingAndModel(t *testing.T) {
	r := authed()
	h := NewEvalHandler(nil, nil, nil, nil, &fakeKeys{ready: service.Readiness{Model: true}}, nil)
	r.GET("/eval", h.Run)
	r.POST("/eval", h.Upload)
	r.POST("/eval/jobs", h.CreateJob)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/eval", nil))
	wantError(t, w, "Add your embedding key in Settings")
	wantError(t, postJSON(r, "/eval", `{}`), "Add your embedding key in Settings")
	wantError(t, postJSON(r, "/eval/jobs", `{}`), "Add your embedding key in Settings")
}

func TestEvalJob_UsesOwnerKeys(t *testing.T) {
	keys := &fakeKeys{}
	ctx, err := jobContext(keys, "owner-7", "job-1")
	if err != nil || ctx == nil {
		t.Fatalf("ctx=%v err=%v", ctx, err)
	}
	if len(keys.userIDs) != 1 || keys.userIDs[0] != "owner-7" {
		t.Fatalf("WithUserKeys called with %v, want the job owner", keys.userIDs)
	}
	if ctx.Done() != nil {
		t.Fatal("job context must be detached from any request")
	}
}
