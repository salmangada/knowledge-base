package models

import "time"

// ProviderSettings holds the user-configured connection details for a single
// model provider. APIKey is stored encrypted at rest by the settings service.
type ProviderSettings struct {
	APIKey  string `json:"api_key,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
	Model   string `json:"model,omitempty"`
}

// EmbeddingSettings holds the user's embedding API key (encrypted at rest).
type EmbeddingSettings struct {
	APIKey string `json:"api_key,omitempty"`
}

// SearchSettings holds the user's key for one web search engine (encrypted at rest).
type SearchSettings struct {
	APIKey string `json:"api_key,omitempty"`
}

// UserSettings stores a user's model provider configuration and defaults.
type UserSettings struct {
	UserID          string                      `json:"user_id"`
	DefaultProvider string                      `json:"default_provider"`
	DefaultModel    string                      `json:"default_model"`
	Providers       map[string]ProviderSettings `json:"providers"`
	Embedding       EmbeddingSettings           `json:"embedding"`
	Search          map[string]SearchSettings   `json:"search"`
	// SummarizeDocuments turns document summaries off for this user when
	// false; nil means on (the default).
	SummarizeDocuments *bool     `json:"summarize_documents,omitempty"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// SummariesOn reports whether this user's documents get summaries.
func (s *UserSettings) SummariesOn() bool {
	return s == nil || s.SummarizeDocuments == nil || *s.SummarizeDocuments
}

func NewUserSettings(userID string) *UserSettings {
	return &UserSettings{
		UserID:          userID,
		DefaultProvider: "auto",
		Providers:       map[string]ProviderSettings{},
		Search:          map[string]SearchSettings{},
	}
}
