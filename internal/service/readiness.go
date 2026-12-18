package service

import (
	"context"
	"errors"

	"github.com/salman/knowledge-base/internal/models"
)

var (
	ErrNeedEmbeddingKey  = errors.New("Add your embedding key in Settings")
	ErrNeedModelKey      = errors.New("Add a model key in Settings")
	ErrNeedSearchKey     = errors.New("Add a search key in Settings")
	ErrNeedPersonalModel = errors.New("Deep research uses your own API key. Add one in Settings.")
)

// IsReadinessError reports whether err is one of the ErrNeed* messages, which
// reach the client verbatim.
func IsReadinessError(err error) bool {
	for _, e := range []error{ErrNeedEmbeddingKey, ErrNeedModelKey, ErrNeedSearchKey, ErrNeedPersonalModel} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// Readiness reports which capabilities a user can currently use.
type Readiness struct {
	Embedding     bool `json:"embedding"`
	Model         bool `json:"model"`
	PersonalModel bool `json:"personal_model"`
	Search        bool `json:"search"`
}

type Capability int

const (
	CapEmbedding Capability = iota
	CapModel
	CapPersonalModel
	CapSearch
)

// Require returns the first missing requirement, checked in the order
// embedding, model/personal model, search; nil when all are met.
func (r Readiness) Require(caps ...Capability) error {
	want := map[Capability]bool{}
	for _, c := range caps {
		want[c] = true
	}
	switch {
	case want[CapEmbedding] && !r.Embedding:
		return ErrNeedEmbeddingKey
	case want[CapModel] && !r.Model:
		return ErrNeedModelKey
	case want[CapPersonalModel] && !r.PersonalModel:
		return ErrNeedPersonalModel
	case want[CapSearch] && !r.Search:
		return ErrNeedSearchKey
	}
	return nil
}

// Readiness computes the user's readiness from saved keys and server config.
func (s *SettingsService) Readiness(ctx context.Context, userID string) (Readiness, error) {
	settings, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		return Readiness{}, err
	}
	return s.readinessOf(settings), nil
}

func (s *SettingsService) readinessOf(settings *models.UserSettings) Readiness {
	personal := false
	for _, name := range knownProviders {
		if s.isPersonalProvider(name, settings.Providers[name]) {
			personal = true
			break
		}
	}
	search := s.cfg.Research.SearXNGURL != "" || len(s.decryptedSearchKeys(settings)) > 0
	return Readiness{
		Embedding:     !s.emb.NeedsKey || s.decryptedEmbeddingKey(settings) != "",
		Model:         personal || s.cfg.Ollama.Enable,
		PersonalModel: personal,
		Search:        search,
	}
}
