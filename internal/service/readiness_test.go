package service

import (
	"context"
	"errors"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
)

func newReadinessSvc(t *testing.T, cfg *config.Config, emb EmbeddingInfo, mutate func(s *SettingsService, us *models.UserSettings)) (*SettingsService, *fakeSettingsRepo) {
	t.Helper()
	cfg.JWT.Secret = "test-secret"
	repo := &fakeSettingsRepo{s: models.NewUserSettings("u1")}
	svc := NewSettingsService(repo, cfg, emb)
	if mutate != nil {
		mutate(svc, repo.s)
	}
	return svc, repo
}

func enc(t *testing.T, s *SettingsService, v string) string {
	t.Helper()
	e, err := s.encrypt(v)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestReadiness_Table(t *testing.T) {
	needs := EmbeddingInfo{Provider: "openai", NeedsKey: true}
	cases := []struct {
		name   string
		cfg    func(*config.Config)
		emb    EmbeddingInfo
		mutate func(t *testing.T, s *SettingsService, us *models.UserSettings)
		want   Readiness
	}{
		{"nothing, key needed", nil, needs, nil, Readiness{}},
		{"embedding key saved", nil, needs, func(t *testing.T, s *SettingsService, us *models.UserSettings) {
			us.Embedding.APIKey = enc(t, s, "sk-emb")
		}, Readiness{Embedding: true}},
		{"embedding needs no key", nil, EmbeddingInfo{NeedsKey: false}, nil, Readiness{Embedding: true}},
		{"personal openai", nil, needs, func(t *testing.T, s *SettingsService, us *models.UserSettings) {
			us.Providers["openai"] = models.ProviderSettings{APIKey: enc(t, s, "sk-x")}
		}, Readiness{Model: true, PersonalModel: true}},
		{"personal ollama url differs", func(c *config.Config) { c.Ollama.BaseURL = "http://srv:11434" }, needs,
			func(t *testing.T, s *SettingsService, us *models.UserSettings) {
				us.Providers["ollama"] = models.ProviderSettings{BaseURL: "http://mine:11434"}
			}, Readiness{Model: true, PersonalModel: true}},
		{"server ollama only", func(c *config.Config) { c.Ollama.Enable = true }, needs, nil,
			Readiness{Model: true, PersonalModel: false}},
		{"one search key", nil, needs, func(t *testing.T, s *SettingsService, us *models.UserSettings) {
			us.Search = map[string]models.SearchSettings{"tavily": {APIKey: enc(t, s, "tvly")}}
		}, Readiness{Search: true}},
		{"searxng configured", func(c *config.Config) { c.Research.SearXNGURL = "http://sx" }, needs, nil,
			Readiness{Search: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			if tc.cfg != nil {
				tc.cfg(cfg)
			}
			svc, _ := newReadinessSvc(t, cfg, tc.emb, func(s *SettingsService, us *models.UserSettings) {
				if tc.mutate != nil {
					tc.mutate(t, s, us)
				}
			})
			got, err := svc.Readiness(context.Background(), "u1")
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestRequire_OrderAndMessages(t *testing.T) {
	none := Readiness{}
	err := none.Require(CapSearch, CapModel, CapEmbedding)
	if !errors.Is(err, ErrNeedEmbeddingKey) || err.Error() != "Add your embedding key in Settings" {
		t.Fatalf("got %v", err)
	}
	err = Readiness{Embedding: true, Model: true}.Require(CapEmbedding, CapModel, CapSearch)
	if !errors.Is(err, ErrNeedSearchKey) || err.Error() != "Add a search key in Settings" {
		t.Fatalf("got %v", err)
	}
	err = Readiness{Embedding: true}.Require(CapModel)
	if !errors.Is(err, ErrNeedModelKey) || err.Error() != "Add a model key in Settings" {
		t.Fatalf("got %v", err)
	}
	// server Ollama only: model ready, not personal
	err = Readiness{Embedding: true, Model: true, Search: true}.Require(CapPersonalModel)
	if !errors.Is(err, ErrNeedPersonalModel) ||
		err.Error() != "Deep research uses your own API key. Add one in Settings." {
		t.Fatalf("got %v", err)
	}
	if err := (Readiness{Embedding: true, Model: true, PersonalModel: true, Search: true}).
		Require(CapEmbedding, CapModel, CapPersonalModel, CapSearch); err != nil {
		t.Fatalf("unexpected %v", err)
	}
}

func TestStreamGenerate_NoClientReturnsNeedModelKey(t *testing.T) {
	s := &ChatService{config: &config.Config{}}
	err := s.streamGenerate(context.Background(), &chatPipelineContext{request: &ChatRequest{}})
	if !errors.Is(err, ErrNeedModelKey) || err.Error() != "Add a model key in Settings" {
		t.Fatalf("got %v", err)
	}
}
