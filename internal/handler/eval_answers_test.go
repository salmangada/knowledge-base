package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service"
)

// scorerLog records which chat scores a run asked for, for whom and where.
type scorerLog struct {
	calls []string
	done  chan struct{}
	last  string
}

func (l *scorerLog) add(call string) {
	l.calls = append(l.calls, call)
	if strings.HasPrefix(call, l.last) {
		close(l.done)
	}
}

func (l *scorerLog) ScoreContext(_ context.Context, _ evaldata.Dataset, kbs []string, _ *service.EvalReport) error {
	l.add("context in " + strings.Join(kbs, ","))
	return nil
}

func (l *scorerLog) ScoreAnswers(_ context.Context, userID string, _ evaldata.Dataset, kbs []string, _ *service.EvalReport) {
	l.add("answers for " + userID + " in " + strings.Join(kbs, ","))
}

func TestEvalCreateJob_GradesAnswersOnlyWhenAsked(t *testing.T) {
	for body, want := range map[string][]string{
		`{"kb_ids":["kbB","kbA"],"dataset":{"queries":[{"query":"q","evidence":"x"}]}}`:                      {"context in kbB"},
		`{"kb_ids":["kbB","kbA"],"grade_answers":true,"dataset":{"queries":[{"query":"q","evidence":"x"}]}}`: {"context in kbB", "answers for B in kbB"},
	} {
		log := &scorerLog{done: make(chan struct{}), last: strings.SplitN(want[len(want)-1], " ", 2)[0]}
		r := newEvalRouter(twoUserKBs(), &fakeJobRepo{jobs: map[string]*models.EvalJob{}}, &evalRecorder{chat: log}, "B")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/eval/jobs", strings.NewReader(body)))
		if w.Code != http.StatusCreated {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		<-log.done
		if !reflect.DeepEqual(log.calls, want) {
			t.Errorf("%s ran %v, want %v", body, log.calls, want)
		}
	}
}
