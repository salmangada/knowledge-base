package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
)

// Cross-user tests: the caller is always user B; kbA, sA and jobA belong to A.

func (r *ownKBRepo) ListByUserID(_ context.Context, userID string) ([]*models.KnowledgeBase, error) {
	var out []*models.KnowledgeBase
	for _, kb := range r.kbs {
		if kb.UserID == userID && kb.Type != models.KBTypeGraph { // as the SQL does
			c := *kb
			out = append(out, &c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *ownKBRepo) ListAllIDs(context.Context) ([]string, error) {
	var ids []string
	for id := range r.kbs {
		ids = append(ids, id)
	}
	return ids, nil
}

func twoUserKBs() *ownKBRepo {
	return &ownKBRepo{kbs: map[string]*models.KnowledgeBase{
		"kbA": {ID: "kbA", UserID: "A"},
		"kbB": {ID: "kbB", UserID: "B"},
		// B's own Graph section: as unreachable from here as A's knowledge base.
		"sectionB": {ID: "sectionB", UserID: "B", Type: models.KBTypeGraph},
	}}
}

func asUser(id string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userID", id) })
	return r
}

// ---- eval ----

type fakeJobRepo struct {
	repository.EvalJobRepository
	mu      sync.Mutex
	jobs    map[string]*models.EvalJob
	created []*models.EvalJob
	updated int
}

func (r *fakeJobRepo) Create(_ context.Context, j *models.EvalJob) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := *j
	r.created = append(r.created, &c)
	return nil
}
func (r *fakeJobRepo) GetByID(_ context.Context, id string) (*models.EvalJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	c := *j
	return &c, nil
}
func (r *fakeJobRepo) Update(context.Context, *models.EvalJob) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updated++
	return nil
}

func (r *fakeJobRepo) Delete(_ context.Context, id, userID string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	if !ok || j.UserID != userID {
		return false, nil
	}
	delete(r.jobs, id)
	return true, nil
}

// evalRecorder captures every KB id an eval run could search.
type evalRecorder struct {
	mu   sync.Mutex
	ids  []string
	ran  chan struct{}
	chat chatScorer
}

func (e *evalRecorder) run(_ context.Context, d evaldata.Dataset, fallback []string) (*service.EvalReport, error) {
	e.mu.Lock()
	e.ids = append(e.ids, fallback...)
	e.ids = append(e.ids, d.DefaultKBIDs...)
	for _, q := range d.Queries {
		e.ids = append(e.ids, q.KnowledgeBaseIDs...)
	}
	e.mu.Unlock()
	if e.ran != nil {
		e.ran <- struct{}{}
	}
	return &service.EvalReport{}, nil
}

func (e *evalRecorder) seen() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.ids...)
}

func newEvalRouter(kbs *ownKBRepo, jobs *fakeJobRepo, rec *evalRecorder, caller string) *gin.Engine {
	h := NewEvalHandler(nil, kbs, nil, jobs, &fakeKeys{ready: service.Readiness{Embedding: true, Model: true}}, rec.chat)
	h.runEval = rec.run
	r := asUser(caller)
	r.GET("/eval", h.Run)
	r.POST("/eval", h.Upload)
	r.POST("/eval/jobs", h.CreateJob)
	r.GET("/eval/jobs/:id", h.GetJob)
	r.DELETE("/eval/jobs/:id", h.DeleteJob)
	return r
}

func assertOnlyOwn(t *testing.T, ids []string) {
	t.Helper()
	for _, id := range ids {
		if id != "kbB" {
			t.Fatalf("eval reached KB %q; B may only reach kbB (all: %v)", id, ids)
		}
	}
}

func TestEval_FallbackUsesCallersKBsOnly(t *testing.T) {
	rec := &evalRecorder{}
	r := newEvalRouter(twoUserKBs(), &fakeJobRepo{}, rec, "B")
	w := doReq(r, "POST", "/eval", []byte(`{"queries":[{"query":"q","evidence":"x"}]}`), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("code %d %s", w.Code, w.Body.String())
	}
	got := rec.seen()
	if len(got) == 0 {
		t.Fatal("expected B's own KB as the fallback")
	}
	assertOnlyOwn(t, got)
}

func TestEval_ForeignIDsFilteredFromEverySource(t *testing.T) {
	rec := &evalRecorder{}
	r := newEvalRouter(twoUserKBs(), &fakeJobRepo{}, rec, "B")
	body := `{"default_kb_ids":["kbA","kbB","sectionB"],"queries":[{"query":"q","knowledge_base_ids":["kbA","kbB","sectionB"],"evidence":"x"},{"query":"q2","knowledge_base_ids":["kbA"],"evidence":"x"}]}`
	w := doReq(r, "POST", "/eval?kb_ids=kbA,kbB,sectionB", []byte(body), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("code %d %s", w.Code, w.Body.String())
	}
	assertOnlyOwn(t, rec.seen())
}

func TestEval_NothingOwned400(t *testing.T) {
	kbs := &ownKBRepo{kbs: map[string]*models.KnowledgeBase{"kbA": {ID: "kbA", UserID: "A"}}}
	rec := &evalRecorder{}
	jobs := &fakeJobRepo{}
	r := newEvalRouter(kbs, jobs, rec, "B")

	wantError(t, doReq(r, "POST", "/eval", []byte(`{"queries":[{"query":"q","evidence":"x"}]}`), "application/json"), "No knowledge bases selected")
	wantError(t, doReq(r, "POST", "/eval?kb_ids=kbA", []byte(`{"queries":[{"query":"q","knowledge_base_ids":["kbA"],"evidence":"x"}]}`), "application/json"), "No knowledge bases selected")
	wantError(t, doReq(r, "POST", "/eval/jobs", []byte(`{"kb_ids":["kbA"],"dataset":{"queries":[{"query":"q","evidence":"x"}]}}`), "application/json"), "No knowledge bases selected")
	if len(rec.seen()) != 0 || len(jobs.created) != 0 {
		t.Fatalf("side effects: ran=%v jobs=%d", rec.seen(), len(jobs.created))
	}
}

func TestEvalJob_ForeignIDsFilteredAndStored(t *testing.T) {
	rec := &evalRecorder{ran: make(chan struct{}, 1)}
	jobs := &fakeJobRepo{}
	r := newEvalRouter(twoUserKBs(), jobs, rec, "B")
	body := `{"kb_ids":["kbA","kbB","sectionB"],"dataset":{"default_kb_ids":["kbA","sectionB"],"queries":[{"query":"q","knowledge_base_ids":["kbA"],"evidence":"x"}]}}`
	w := doReq(r, "POST", "/eval/jobs", []byte(body), "application/json")
	if w.Code != http.StatusCreated {
		t.Fatalf("code %d %s", w.Code, w.Body.String())
	}
	select {
	case <-rec.ran:
	case <-time.After(2 * time.Second):
		t.Fatal("job never ran")
	}
	assertOnlyOwn(t, rec.seen())
	if len(jobs.created) != 1 || jobs.created[0].KBIDs != "kbB" || strings.Contains(jobs.created[0].Dataset, "kbA") {
		t.Fatalf("stored job: %+v", jobs.created)
	}
}

func TestEvalJob_GetOtherUsersJob404(t *testing.T) {
	jobs := &fakeJobRepo{jobs: map[string]*models.EvalJob{"jobA": {ID: "jobA", UserID: "A", Status: "completed", Report: `{"results":[{"preview":["secret"]}]}`}}}
	r := newEvalRouter(twoUserKBs(), jobs, &evalRecorder{}, "B")
	w := doReq(r, "GET", "/eval/jobs/jobA", nil, "")
	if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("code %d body %s, want 404", w.Code, w.Body.String())
	}
	r = newEvalRouter(twoUserKBs(), jobs, &evalRecorder{}, "A")
	if w := doReq(r, "GET", "/eval/jobs/jobA", nil, ""); w.Code != http.StatusOK {
		t.Fatalf("owner: code %d", w.Code)
	}
}

// ---- search and chat ----

func TestSearch_ForeignKB404(t *testing.T) {
	r := asUser("B")
	r.POST("/search", NewSearchHandler(nil, twoUserKBs(), &fakeKeys{ready: service.Readiness{Embedding: true}}).Search)
	for _, ids := range []string{`["kbA"]`, `["kbB","kbA"]`, `["missing"]`, `["sectionB"]`} {
		w := postJSON(r, "/search", `{"query":"q","knowledge_base_ids":`+ids+`}`)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: code %d %s, want 404", ids, w.Code, w.Body.String())
		}
	}
}

type fakeSessionRepo struct {
	repository.SessionRepository
	mu       sync.Mutex
	sessions map[string]*models.Session
	updated  int
	deleted  int
}

func (r *fakeSessionRepo) GetByID(_ context.Context, id string) (*models.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	c := *s
	return &c, nil
}
func (r *fakeSessionRepo) Update(context.Context, *models.Session) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updated++
	return nil
}
func (r *fakeSessionRepo) Delete(context.Context, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleted++
	return nil
}

type fakeMessageRepo struct {
	repository.MessageRepository
	mu      sync.Mutex
	read    int
	created int
	deleted int
}

func (r *fakeMessageRepo) GetRecentBySession(context.Context, string, int) ([]*models.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.read++
	return []*models.Message{{ID: "m1", Content: "secret"}}, nil
}
func (r *fakeMessageRepo) Create(context.Context, *models.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.created++
	return nil
}
func (r *fakeMessageRepo) DeleteBySessionID(context.Context, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleted++
	return nil
}

func TestChat_CrossUserSessionsAndKBs404(t *testing.T) {
	sessions := &fakeSessionRepo{sessions: map[string]*models.Session{
		"sA": {ID: "sA", UserID: "A"},
		"sB": {ID: "sB", UserID: "B"},
	}}
	msgs := &fakeMessageRepo{}
	svc := service.NewChatService(nil, nil, nil, msgs, sessions, nil, nil, twoUserKBs(), &config.Config{})
	h := NewChatHandler(svc, &fakeKeys{ready: service.Readiness{Embedding: true, Model: true}})
	r := asUser("B")
	r.POST("/chat/:session_id", h.Chat)
	r.GET("/sessions/:id/messages", h.GetMessages)
	r.PUT("/sessions/:id", h.UpdateSession)
	r.DELETE("/sessions/:id", h.DeleteSession)

	cases := []struct{ name, method, path, body string }{
		{"post into A's session", "POST", "/chat/sA", `{"query":"hi"}`},
		{"post with A's KB", "POST", "/chat/sB", `{"query":"hi","knowledge_base_ids":["kbA"]}`},
		{"post with mixed KBs", "POST", "/chat/sB", `{"query":"hi","knowledge_base_ids":["kbB","kbA"]}`},
		{"post with own Graph section", "POST", "/chat/sB", `{"query":"hi","knowledge_base_ids":["sectionB"]}`},
		{"post into missing session", "POST", "/chat/nope", `{"query":"hi"}`},
		{"read A's messages", "GET", "/sessions/sA/messages", ""},
		{"rename A's session", "PUT", "/sessions/sA", `{"title":"x"}`},
		{"delete A's session", "DELETE", "/sessions/sA", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doReq(r, tc.method, tc.path, []byte(tc.body), "application/json")
			if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "secret") {
				t.Fatalf("code %d body %s, want 404", w.Code, w.Body.String())
			}
		})
	}
	if msgs.read != 0 || msgs.created != 0 || msgs.deleted != 0 || sessions.updated != 0 || sessions.deleted != 0 {
		t.Fatalf("side effects: %+v %+v", msgs, sessions)
	}

	// The owner still reads their own messages.
	w := doReq(r, "GET", "/sessions/sB/messages", nil, "")
	var body struct{ Messages []models.Message }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Messages) != 1 {
		t.Fatalf("owner read: %d %s", w.Code, w.Body.String())
	}
}
