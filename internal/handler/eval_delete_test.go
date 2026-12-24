package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
)

func TestEvalDeleteJob(t *testing.T) {
	jobs := &fakeJobRepo{jobs: map[string]*models.EvalJob{
		"done":    {ID: "done", UserID: "B", Status: "completed"},
		"failed":  {ID: "failed", UserID: "B", Status: "failed"},
		"running": {ID: "running", UserID: "B", Status: "processing"},
		"queued":  {ID: "queued", UserID: "B", Status: "pending"},
		"theirs":  {ID: "theirs", UserID: "A", Status: "completed"},
	}}
	r := newEvalRouter(twoUserKBs(), jobs, &evalRecorder{}, "B")

	for _, tc := range []struct {
		id   string
		want int
	}{
		{"done", http.StatusNoContent},
		{"failed", http.StatusNoContent},
		{"running", http.StatusConflict},
		{"queued", http.StatusConflict},
		{"theirs", http.StatusNotFound},
		{"missing", http.StatusNotFound},
		{"done", http.StatusNotFound}, // already gone
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/eval/jobs/"+tc.id, nil))
		if w.Code != tc.want {
			t.Errorf("DELETE %s = %d, want %d (%s)", tc.id, w.Code, tc.want, w.Body.String())
		}
	}
	for _, id := range []string{"running", "queued", "theirs"} {
		if _, ok := jobs.jobs[id]; !ok {
			t.Errorf("job %s was deleted", id)
		}
	}
}
