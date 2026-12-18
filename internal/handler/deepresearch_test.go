package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/deepresearch"
)

type fakeDRService struct {
	createErr error
	report    *models.ResearchReport
	getErr    error
	list      []*models.ResearchReport
	replay    []deepresearch.Event
	live      chan deepresearch.Event
}

func (f *fakeDRService) Create(context.Context, string, deepresearch.CreateInput) (*models.ResearchReport, error) {
	return f.report, f.createErr
}
func (f *fakeDRService) List(context.Context, string) ([]*models.ResearchReport, error) {
	return f.list, nil
}
func (f *fakeDRService) Get(_ context.Context, user, _ string) (*models.ResearchReport, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.report == nil || f.report.UserID != user {
		return nil, deepresearch.ErrNotFound
	}
	return f.report, nil
}
func (f *fakeDRService) Cancel(ctx context.Context, user, id string) error {
	_, err := f.Get(ctx, user, id)
	return err
}
func (f *fakeDRService) Delete(ctx context.Context, user, id string) error {
	_, err := f.Get(ctx, user, id)
	return err
}
func (f *fakeDRService) Events(ctx context.Context, user, id string, _ int) ([]deepresearch.Event, <-chan deepresearch.Event, func(), error) {
	if f.report != nil && f.report.UserID != user {
		return nil, nil, func() {}, deepresearch.ErrNotFound
	}
	return f.replay, f.live, func() {}, nil
}
func (f *fakeDRService) Replay(context.Context, string, string, int) ([]deepresearch.Event, error) {
	return nil, nil
}

type fakeClients struct{}

func (fakeClients) WithUserKeys(ctx context.Context, _ string) (context.Context, error) {
	return ctx, nil
}
func (fakeClients) Readiness(context.Context, string) (service.Readiness, error) {
	return service.Readiness{Embedding: true, Model: true, PersonalModel: true, Search: true}, nil
}

func drRouter(f *fakeDRService, user string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := &DeepResearchHandler{svc: f, settingsSvc: fakeClients{}}
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userID", user) })
	r.POST("/reports", h.Create)
	r.GET("/reports", h.List)
	r.GET("/reports/:id", h.Get)
	r.GET("/reports/:id/events", h.Events)
	r.POST("/reports/:id/cancel", h.Cancel)
	r.DELETE("/reports/:id", h.Delete)
	r.GET("/reports/:id/download", h.Download)
	return r
}

func do(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func ev(seq int, typ string, data string) deepresearch.Event {
	return deepresearch.Event{Seq: seq, Type: typ, Data: json.RawMessage(data)}
}

func sseContext(body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/events", strings.NewReader(body))
	return c, w
}

func seqsIn(body string) []string {
	var out []string
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var e struct{ Seq int }
		_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e)
		out = append(out, strconv.Itoa(e.Seq))
	}
	return out
}

func TestStreamReport_ReplayThenLiveNoDuplicates(t *testing.T) {
	c, w := sseContext("")
	live := make(chan deepresearch.Event, 4)
	live <- ev(3, "section", `{}`)
	live <- ev(4, "section", `{}`)
	live <- ev(5, "complete", `{}`)
	live <- ev(6, "section", `{}`) // after the terminal event: never written
	streamReport(c, []deepresearch.Event{ev(1, "status", `{}`), ev(2, "plan", `{}`), ev(3, "section", `{}`)}, live, false, time.Hour, nil)
	if got := strings.Join(seqsIn(w.Body.String()), ","); got != "1,2,3,4,5" {
		t.Fatalf("seqs = %s\n%s", got, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `data: {"seq":1,"type":"status","data":{}}`+"\n\n") {
		t.Fatalf("frame format: %s", w.Body.String())
	}
}

func TestStreamReport_TerminalReturnsAfterReplay(t *testing.T) {
	c, w := sseContext("")
	live := make(chan deepresearch.Event) // never written; must not be read
	streamReport(c, []deepresearch.Event{ev(1, "status", `{}`)}, live, true, time.Hour, nil)
	if got := strings.Join(seqsIn(w.Body.String()), ","); got != "1" {
		t.Fatalf("seqs = %s", got)
	}
}

func TestStreamReport_DeltaPassesThrough(t *testing.T) {
	c, w := sseContext("")
	live := make(chan deepresearch.Event, 2)
	live <- ev(0, "delta", `{"text":"hi"}`)
	live <- ev(4, "complete", `{}`)
	streamReport(c, []deepresearch.Event{ev(1, "a", `{}`), ev(2, "a", `{}`), ev(3, "a", `{}`)}, live, false, time.Hour, nil)
	if !strings.Contains(w.Body.String(), `"type":"delta"`) {
		t.Fatalf("delta missing: %s", w.Body.String())
	}
}

func TestStreamReport_ClosedLiveRefetchesOnce(t *testing.T) {
	c, w := sseContext("")
	live := make(chan deepresearch.Event, 2)
	live <- ev(3, "section", `{}`)
	close(live) // dropped as a slow subscriber: no terminal seen
	calls, gotAfter := 0, -1
	refetch := func(after int) ([]deepresearch.Event, error) {
		calls++
		gotAfter = after
		return []deepresearch.Event{ev(3, "section", `{}`), ev(4, "complete", `{}`)}, nil
	}
	streamReport(c, []deepresearch.Event{ev(1, "a", `{}`), ev(2, "a", `{}`)}, live, false, time.Hour, refetch)
	if calls != 1 || gotAfter != 3 {
		t.Fatalf("calls=%d after=%d", calls, gotAfter)
	}
	if got := strings.Join(seqsIn(w.Body.String()), ","); got != "1,2,3,4" {
		t.Fatalf("seqs = %s", got)
	}
	if strings.Count(w.Body.String(), `"type":"complete"`) != 1 {
		t.Fatalf("complete not exactly once: %s", w.Body.String())
	}
}

func TestStreamReport_WritesPing(t *testing.T) {
	c, w := sseContext("")
	live := make(chan deepresearch.Event)
	go func() {
		time.Sleep(60 * time.Millisecond)
		live <- ev(1, "complete", `{}`)
	}()
	streamReport(c, nil, live, false, 10*time.Millisecond, nil)
	if !strings.Contains(w.Body.String(), ": ping\n\n") {
		t.Fatalf("no ping: %q", w.Body.String())
	}
}

func TestCreate_Busy409IncludesReportID(t *testing.T) {
	f := &fakeDRService{createErr: &deepresearch.ErrUserBusy{ReportID: "r-9"}}
	w := do(drRouter(f, "u1"), http.MethodPost, "/reports", `{"query":"x"}`)
	if w.Code != 409 {
		t.Fatalf("code %d", w.Code)
	}
	var body map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["report_id"] != "r-9" || body["error"] != "A deep research run is already in progress" {
		t.Fatalf("body %v", body)
	}
}

func TestCreate_ErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		code int
	}{
		{&deepresearch.ValidationError{Msg: "bad"}, 400},
		{deepresearch.ErrNoPersonalKey, 400},
		{deepresearch.ErrWebUnavailable, 400},
		{errors.New("db down"), 500},
	}
	for _, tc := range cases {
		w := do(drRouter(&fakeDRService{createErr: tc.err}, "u1"), http.MethodPost, "/reports", `{}`)
		if w.Code != tc.code {
			t.Errorf("%v: code %d", tc.err, w.Code)
		}
		if tc.code == 500 && strings.Contains(w.Body.String(), "db down") {
			t.Error("internal error leaked")
		}
	}
}

func TestCreate_Accepted202EmptyListsAreArrays(t *testing.T) {
	now := time.Now()
	f := &fakeDRService{report: &models.ResearchReport{ID: "r1", UserID: "u1", Status: "queued", CreatedAt: now, UpdatedAt: now}}
	w := do(drRouter(f, "u1"), http.MethodPost, "/reports", `{"query":"x"}`)
	if w.Code != 202 {
		t.Fatalf("code %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "0001-01-01") {
		t.Fatalf("zero timestamp: %s", w.Body.String())
	}
	for _, want := range []string{`"kb_ids":[]`, `"sources":[]`, `"stats":{}`, `"outline":null`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body.String())
		}
	}
}

func TestList_EmptyIsArrayAndOmitsBody(t *testing.T) {
	w := do(drRouter(&fakeDRService{}, "u1"), http.MethodGet, "/reports", "")
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("body %s", w.Body.String())
	}
	f := &fakeDRService{list: []*models.ResearchReport{{ID: "r1", ReportMD: "secret"}}}
	w = do(drRouter(f, "u1"), http.MethodGet, "/reports", "")
	if strings.Contains(w.Body.String(), "report_md") {
		t.Fatalf("list has body: %s", w.Body.String())
	}
}

func TestDownload_HeadersAndSlug(t *testing.T) {
	f := &fakeDRService{report: &models.ResearchReport{ID: "r1", UserID: "u1", Status: "completed",
		Title: "Solid-State Batteries: 2026 Outlook!", ReportMD: "# Hello"}}
	w := do(drRouter(f, "u1"), http.MethodGet, "/reports/r1/download", "")
	if w.Code != 200 {
		t.Fatalf("code %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/markdown; charset=utf-8" {
		t.Fatalf("ct %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="solid-state-batteries-2026-outlook.md"` {
		t.Fatalf("cd %q", cd)
	}
	if w.Body.String() != "# Hello" {
		t.Fatalf("body %q", w.Body.String())
	}
}

func TestDownload_EmptyTitleSlug(t *testing.T) {
	if got := reportSlug("!!!"); got != "research-report" {
		t.Fatal(got)
	}
	if got := reportSlug(strings.Repeat("a", 100)); len(got) != 60 {
		t.Fatal(len(got))
	}
}

func TestDownload_NotCompleted409(t *testing.T) {
	f := &fakeDRService{report: &models.ResearchReport{ID: "r1", UserID: "u1", Status: "running"}}
	if w := do(drRouter(f, "u1"), http.MethodGet, "/reports/r1/download", ""); w.Code != 409 {
		t.Fatalf("code %d", w.Code)
	}
}

func TestOwnership_OtherUserGets404(t *testing.T) {
	f := &fakeDRService{report: &models.ResearchReport{ID: "r1", UserID: "u1", Status: "completed"}}
	r := drRouter(f, "u2")
	for _, tc := range [][2]string{
		{http.MethodGet, "/reports/r1"},
		{http.MethodPost, "/reports/r1/cancel"},
		{http.MethodDelete, "/reports/r1"},
		{http.MethodGet, "/reports/r1/download"},
		{http.MethodGet, "/reports/r1/events"},
	} {
		if w := do(r, tc[0], tc[1], ""); w.Code != 404 {
			t.Errorf("%s %s: code %d", tc[0], tc[1], w.Code)
		}
	}
}

func TestCancelAndDelete_OK(t *testing.T) {
	f := &fakeDRService{report: &models.ResearchReport{ID: "r1", UserID: "u1"}}
	r := drRouter(f, "u1")
	if w := do(r, http.MethodPost, "/reports/r1/cancel", ""); w.Code != 200 {
		t.Fatalf("cancel %d", w.Code)
	}
	if w := do(r, http.MethodDelete, "/reports/r1", ""); w.Code != 204 {
		t.Fatalf("delete %d", w.Code)
	}
}

func TestEvents_StreamsReplayForFinishedReport(t *testing.T) {
	f := &fakeDRService{replay: []deepresearch.Event{ev(1, "status", `{}`), ev(2, "complete", `{}`)}}
	w := do(drRouter(f, "u1"), http.MethodGet, "/reports/r1/events", "")
	if ct := w.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("ct %q", ct)
	}
	if got := strings.Join(seqsIn(w.Body.String()), ","); got != "1,2" {
		t.Fatalf("seqs %s", got)
	}
}

func TestStreamReport_FlushesHeadersWithEmptyReplay(t *testing.T) {
	c, w := sseContext("")
	streamReport(c, nil, nil, true, time.Hour, nil)
	if !w.Flushed || w.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("flushed=%v ct=%q", w.Flushed, w.Header().Get("Content-Type"))
	}
}

func TestSeqsIn_TwoDigits(t *testing.T) {
	if got := strings.Join(seqsIn("data: {\"seq\":12}\n\n"), ","); got != "12" {
		t.Fatal(got)
	}
}
