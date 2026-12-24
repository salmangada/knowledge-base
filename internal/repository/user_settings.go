package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

type UserSettingsRepository interface {
	GetByUserID(ctx context.Context, userID string) (*models.UserSettings, error)
	Upsert(ctx context.Context, settings *models.UserSettings) error
}

type userSettingsRepository struct {
	db *sqlx.DB
}

func NewUserSettingsRepository(db *sqlx.DB) UserSettingsRepository {
	return &userSettingsRepository{db: db}
}

func (r *userSettingsRepository) GetByUserID(ctx context.Context, userID string) (*models.UserSettings, error) {
	var raw string
	err := r.db.GetContext(ctx, &raw,
		`SELECT settings::text FROM user_settings WHERE user_id = $1`, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.NewUserSettings(userID), nil
		}
		return nil, err
	}

	var parsed struct {
		DefaultProvider string                             `json:"default_provider"`
		DefaultModel    string                             `json:"default_model"`
		Providers       map[string]models.ProviderSettings `json:"providers"`
		Embedding       models.EmbeddingSettings           `json:"embedding"`
		Search          map[string]models.SearchSettings   `json:"search"`
		Summarize       *bool                              `json:"summarize_documents"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, err
	}

	return &models.UserSettings{
		UserID:          userID,
		DefaultProvider: parsed.DefaultProvider,
		DefaultModel:    parsed.DefaultModel,
		Providers:       parsed.Providers,
		Embedding:       parsed.Embedding,
		Search:          parsed.Search,

		SummarizeDocuments: parsed.Summarize,
	}, nil
}

func (r *userSettingsRepository) Upsert(ctx context.Context, settings *models.UserSettings) error {
	settingsJSON, err := json.Marshal(map[string]interface{}{
		"default_provider": settings.DefaultProvider,
		"default_model":    settings.DefaultModel,
		"providers":        settings.Providers,
		"embedding":        settings.Embedding,
		"search":           settings.Search,
		// nil (the default, on) is stored as null.
		"summarize_documents": settings.SummarizeDocuments,
	})
	if err != nil {
		return err
	}

	_, err = r.db.ExecContext(ctx, `
		INSERT INTO user_settings (user_id, settings, created_at, updated_at)
		VALUES ($1, $2, NOW(), NOW())
		ON CONFLICT (user_id)
		DO UPDATE SET settings = EXCLUDED.settings, updated_at = NOW()`,
		settings.UserID, string(settingsJSON))
	return err
}
