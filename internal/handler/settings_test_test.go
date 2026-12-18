package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service"
)

type memSettings struct{ s *models.UserSettings }

func (m *memSettings) GetByUserID(context.Context, string) (*models.UserSettings, error) {
	return m.s, nil
}
func (m *memSettings) Upsert(_ context.Context, s *models.UserSettings) error { m.s = s; return nil }

func TestSettingsTest_Endpoint(t *testing.T) {
	cfg := &config.Config{}
	cfg.JWT.Secret = "x"
	svc := service.NewSettingsService(&memSettings{s: models.NewUserSettings("u1")}, cfg, service.EmbeddingInfo{NeedsKey: true})
	r := authed()
	r.POST("/settings/test", NewSettingsHandler(svc).Test)

	if w := postJSON(r, "/settings/test", `{"target":"bogus"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown target: %d", w.Code)
	}
	w := postJSON(r, "/settings/test", `{"target":"tavily"}`)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"message":"Add a search key in Settings","ok":false}` {
		t.Fatalf("code %d body %s", w.Code, w.Body.String())
	}
}
