package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
)

func TestEvalCreateJob_SavesDatasetAndKBNames(t *testing.T) {
	kbs := twoUserKBs()
	kbs.kbs["kbB"].Name = "Kestrel docs"
	kbs.kbs["kbB2"] = &models.KnowledgeBase{ID: "kbB2", UserID: "B", Name: "Orion docs"}
	jobs := &fakeJobRepo{jobs: map[string]*models.EvalJob{}}
	rec := &evalRecorder{ran: make(chan struct{}, 1)}
	r := newEvalRouter(kbs, jobs, rec, "B")

	body := `{"kb_ids":["kbB","kbA"],"dataset_name":"C:\\golden\\golden_kestrel_orion.json",
		"dataset":{"queries":[{"query":"q1","expected_evidence":["x"]},{"query":"q2","knowledge_base_ids":["kbB2"],"expected_evidence":["y"]}]}}`
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/eval/jobs", strings.NewReader(body)))
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	<-rec.ran

	var resp evalJobResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.DatasetName != "golden_kestrel_orion.json" || resp.QueryCount != 2 {
		t.Fatalf("dataset %q, %d questions", resp.DatasetName, resp.QueryCount)
	}
	// kbA belongs to someone else: never named. q2 searches kbB2 only.
	want := []evalKB{{"kbB", "Kestrel docs"}, {"kbB2", "Orion docs"}}
	if len(resp.KBs) != 2 || resp.KBs[0] != want[0] || resp.KBs[1] != want[1] {
		t.Fatalf("knowledge bases %+v", resp.KBs)
	}
}

func TestEvalCreateJob_BuiltInDatasetLabel(t *testing.T) {
	if got := datasetLabel("ignored.json", false); got != BuiltInDatasetName {
		t.Fatalf("built-in: %q", got)
	}
	if got := datasetLabel("  \x00 ", true); got != "Uploaded dataset" {
		t.Fatalf("blank upload: %q", got)
	}
	if got := datasetLabel(strings.Repeat("é", 300), true); len([]rune(got)) != 200 {
		t.Fatalf("not clipped: %d", len([]rune(got)))
	}
}

func TestEvalJobResponse_OldJobsHaveEmptyDetails(t *testing.T) {
	resp := evalJobResponseFromModel(&models.EvalJob{ID: "old", Status: "completed"})
	if resp.KBs == nil || len(resp.KBs) != 0 || resp.DatasetName != "" {
		t.Fatalf("%+v", resp)
	}
}
