package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
)

// memFeedback holds the feedback on user A's answer "a1".
type memFeedback struct {
	rating models.Rating
	reason string
	golden []*models.GoldenQuestion
}

func (m *memFeedback) own(userID, messageID string) error {
	if userID != "A" || messageID != "a1" {
		return repository.ErrNotFound
	}
	return nil
}

func (m *memFeedback) Save(_ context.Context, userID, messageID string, rating models.Rating, reason string) error {
	if err := m.own(userID, messageID); err != nil {
		return err
	}
	m.rating, m.reason = rating, reason
	return nil
}

func (m *memFeedback) Delete(_ context.Context, userID, messageID string) error {
	if err := m.own(userID, messageID); err != nil {
		return err
	}
	m.rating = ""
	return nil
}

func (m *memFeedback) ListToReview(_ context.Context, userID string) ([]*models.Feedback, error) {
	if userID != "A" || m.rating != models.RatingDown {
		return []*models.Feedback{}, nil
	}
	return []*models.Feedback{{MessageID: "a1", Rating: m.rating, Reason: m.reason, Question: "How long?"}}, nil
}

func (m *memFeedback) AddGolden(_ context.Context, q *models.GoldenQuestion, messageID string) error {
	if err := m.own(q.UserID, messageID); err != nil {
		return err
	}
	m.golden = append(m.golden, q)
	return nil
}

func (m *memFeedback) ListGolden(_ context.Context, userID string) ([]*models.GoldenQuestion, error) {
	out := []*models.GoldenQuestion{}
	for _, q := range m.golden {
		if q.UserID == userID {
			out = append(out, q)
		}
	}
	return out, nil
}

func (m *memFeedback) DeleteGolden(_ context.Context, userID, id string) error {
	for i, q := range m.golden {
		if q.UserID == userID && q.ID == id {
			m.golden = append(m.golden[:i], m.golden[i+1:]...)
			return nil
		}
	}
	return repository.ErrNotFound
}

func feedbackAPI(user string, repo *memFeedback) func(method, path, body string) (int, string) {
	r := asUser(user)
	h := NewFeedbackHandler(repo)
	r.PUT("/messages/:id/feedback", h.Save)
	r.DELETE("/messages/:id/feedback", h.Delete)
	r.GET("/eval/feedback", h.ListToReview)
	r.GET("/eval/golden", h.ListGolden)
	r.POST("/eval/golden", h.AddGolden)
	r.DELETE("/eval/golden/:id", h.DeleteGolden)
	return func(method, path, body string) (int, string) {
		w := doReq(r, method, path, []byte(body), "application/json")
		return w.Code, w.Body.String()
	}
}

func TestFeedback_RateReviewAndAddToTheGoldenSet(t *testing.T) {
	repo := &memFeedback{}
	call := feedbackAPI("A", repo)

	if code, body := call("PUT", "/messages/a1/feedback", `{"rating":"down","reason":"  It is seven days  "}`); code != http.StatusNoContent {
		t.Fatalf("rate: %d %s", code, body)
	}
	if repo.reason != "It is seven days" {
		t.Fatalf("reason = %q", repo.reason)
	}
	if code, body := call("GET", "/eval/feedback", ""); code != http.StatusOK || !strings.Contains(body, `"question":"How long?"`) {
		t.Fatalf("to review: %d %s", code, body)
	}

	code, body := call("POST", "/eval/golden", `{"message_id":"a1","query":" How long are messages kept? ","evidence":["seven days"," ",""]}`)
	var added models.GoldenQuestion
	if code != http.StatusCreated || json.Unmarshal([]byte(body), &added) != nil || added.ID == "" {
		t.Fatalf("add: %d %s", code, body)
	}
	if q := repo.golden[0]; q.Query != "How long are messages kept?" || len(q.Evidence) != 1 || q.UserID != "A" {
		t.Fatalf("golden question = %+v", q)
	}
	// The browser runs the list as a dataset, so it has the dataset's field names.
	if code, body := call("GET", "/eval/golden", ""); code != http.StatusOK || !strings.Contains(body, `"queries":[{`) || !strings.Contains(body, `"evidence":["seven days"]`) {
		t.Fatalf("golden set: %d %s", code, body)
	}
	if code, _ := call("DELETE", "/eval/golden/"+added.ID, ""); code != http.StatusNoContent || len(repo.golden) != 0 {
		t.Fatalf("remove: %d", code)
	}
	if code, _ := call("DELETE", "/messages/a1/feedback", ""); code != http.StatusNoContent || repo.rating != "" {
		t.Fatalf("take back: %d", code)
	}
}

func TestFeedback_BadInputIs400(t *testing.T) {
	call := feedbackAPI("A", &memFeedback{})
	long := strings.Repeat("é", 2001)
	for name, c := range map[string]struct{ method, path, body string }{
		"unknown rating":   {"PUT", "/messages/a1/feedback", `{"rating":"meh"}`},
		"no rating":        {"PUT", "/messages/a1/feedback", `{}`},
		"long reason":      {"PUT", "/messages/a1/feedback", `{"rating":"down","reason":"` + long + `"}`},
		"no evidence":      {"POST", "/eval/golden", `{"message_id":"a1","query":"q","evidence":[" "]}`},
		"only punctuation": {"POST", "/eval/golden", `{"message_id":"a1","query":"q","evidence":["..."]}`},
		"no question":      {"POST", "/eval/golden", `{"message_id":"a1","query":" ","evidence":["x"]}`},
		"long evidence":    {"POST", "/eval/golden", `{"message_id":"a1","query":"q","evidence":["` + long + `"]}`},
	} {
		if code, body := call(c.method, c.path, c.body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, code, body)
		}
	}
}

func TestFeedback_OtherUsersGet404(t *testing.T) {
	repo := &memFeedback{rating: models.RatingDown, golden: []*models.GoldenQuestion{{ID: "g1", UserID: "A"}}}
	call := feedbackAPI("B", repo)
	for _, c := range []struct{ method, path, body string }{
		{"PUT", "/messages/a1/feedback", `{"rating":"up"}`},
		{"DELETE", "/messages/a1/feedback", ""},
		{"POST", "/eval/golden", `{"message_id":"a1","query":"q","evidence":["x"]}`},
		{"DELETE", "/eval/golden/g1", ""},
	} {
		if code, body := call(c.method, c.path, c.body); code != http.StatusNotFound {
			t.Errorf("%s %s: %d %s, want 404", c.method, c.path, code, body)
		}
	}
	if repo.rating != models.RatingDown || len(repo.golden) != 1 {
		t.Fatalf("another user changed it: %+v", repo)
	}
}
