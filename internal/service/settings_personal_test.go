package service

import (
	"context"
	"sort"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
)

type fakeSettingsRepo struct{ s *models.UserSettings }

func (f *fakeSettingsRepo) GetByUserID(_ context.Context, _ string) (*models.UserSettings, error) {
	return f.s, nil
}
func (f *fakeSettingsRepo) Upsert(_ context.Context, s *models.UserSettings) error {
	f.s = s
	return nil
}

func TestPersonalProviders(t *testing.T) {
	svc := NewSettingsService(nil, &config.Config{}, EmbeddingInfo{})
	blob, err := svc.encrypt("sk-user")
	if err != nil {
		t.Fatal(err)
	}
	repo := &fakeSettingsRepo{s: &models.UserSettings{
		UserID: "u1",
		Providers: map[string]models.ProviderSettings{
			"openai": {APIKey: blob},
			"ollama": {BaseURL: "http://my-box:11434"},
			"claude": {Model: "x"},
		},
	}}
	svc = NewSettingsService(repo, &config.Config{}, EmbeddingInfo{})

	got, err := svc.PersonalProviders(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	if len(got) != 2 || got[0] != "ollama" || got[1] != "openai" {
		t.Fatalf("got %v", got)
	}

	view := svc.providerView("ollama", repo.s)
	if !view.Personal {
		t.Fatal("ollama view should be personal")
	}
	if svc.providerView("claude", repo.s).Personal {
		t.Fatal("claude without key must not be personal")
	}
}

func TestPersonalProviders_ServerOllamaNotPersonal(t *testing.T) {
	cfg := &config.Config{}
	cfg.Ollama.BaseURL = "http://server-ollama:11434"
	cases := []struct {
		name string
		p    models.ProviderSettings
		want bool
	}{
		{"same url", models.ProviderSettings{BaseURL: "http://server-ollama:11434"}, false},
		{"trailing slash", models.ProviderSettings{BaseURL: " http://server-ollama:11434/ "}, false},
		{"different url", models.ProviderSettings{BaseURL: "http://my-box:11434"}, true},
		{"model only", models.ProviderSettings{Model: "llama3"}, false},
	}
	for _, c := range cases {
		repo := &fakeSettingsRepo{s: &models.UserSettings{UserID: "u", Providers: map[string]models.ProviderSettings{"ollama": c.p}}}
		svc := NewSettingsService(repo, cfg, EmbeddingInfo{})
		got, err := svc.PersonalProviders(context.Background(), "u")
		if err != nil {
			t.Fatal(err)
		}
		if (len(got) == 1) != c.want {
			t.Errorf("%s: PersonalProviders=%v want personal=%v", c.name, got, c.want)
		}
		if v := svc.providerView("ollama", repo.s); v.Personal != c.want {
			t.Errorf("%s: view.Personal=%v want %v", c.name, v.Personal, c.want)
		}
	}
}
