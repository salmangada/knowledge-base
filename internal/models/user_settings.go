package models

import "time"

// ProviderSettings holds the user-configured connection details for a single
// model provider. APIKey is stored encrypted at rest by the settings service.
type ProviderSettings struct {
	APIKey  string `json:"api_key,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
	Model   string `json:"model,omitempty"`
}

// UserSettings stores a user's model provider configuration and defaults.
type UserSettings struct {
	UserID          string                      `json:"user_id"`
	DefaultProvider string                      `json:"default_provider"`
	DefaultModel    string                      `json:"default_model"`
	Providers       map[string]ProviderSettings `json:"providers"`
	UpdatedAt       time.Time                   `json:"updated_at"`
}

func NewUserSettings(userID string) *UserSettings {
	return &UserSettings{
		UserID:          userID,
		DefaultProvider: "auto",
		Providers:       map[string]ProviderSettings{},
	}
}
