package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"strings"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
)

var knownProviders = []string{"openai", "claude", "deepseek", "ollama"}

type ProviderView struct {
	Configured bool   `json:"configured"`
	HasUserKey bool   `json:"has_user_key"`
	Personal   bool   `json:"personal"`
	Model      string `json:"model"`
	BaseURL    string `json:"base_url"`
	KeyHint    string `json:"key_hint"`
}

type ProviderUpdate struct {
	APIKey  *string `json:"api_key"`
	BaseURL *string `json:"base_url"`
	Model   *string `json:"model"`
}

type UpdateSettingsRequest struct {
	DefaultProvider string                    `json:"default_provider"`
	DefaultModel    string                    `json:"default_model"`
	Providers       map[string]ProviderUpdate `json:"providers"`
}

type SettingsService struct {
	repo repository.UserSettingsRepository
	cfg  *config.Config
}

func NewSettingsService(
	repo repository.UserSettingsRepository,
	cfg *config.Config,
) *SettingsService {
	return &SettingsService{repo: repo, cfg: cfg}
}

func (s *SettingsService) Get(ctx context.Context, userID string) (map[string]interface{}, error) {
	settings, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	providers := make(map[string]ProviderView, len(knownProviders))
	for _, name := range knownProviders {
		providers[name] = s.providerView(name, settings)
	}

	return map[string]interface{}{
		"default_provider": settings.DefaultProvider,
		"default_model":    settings.DefaultModel,
		"providers":        providers,
	}, nil
}

func (s *SettingsService) Save(ctx context.Context, userID string, req *UpdateSettingsRequest) error {
	settings, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		return err
	}
	if settings.Providers == nil {
		settings.Providers = map[string]models.ProviderSettings{}
	}

	if req.DefaultProvider != "" {
		settings.DefaultProvider = req.DefaultProvider
	}
	// Always assign so the default model can be cleared.
	settings.DefaultModel = strings.TrimSpace(req.DefaultModel)

	for name, update := range req.Providers {
		current := settings.Providers[name]

		if update.APIKey != nil {
			if *update.APIKey == "" {
				current.APIKey = ""
			} else {
				encrypted, err := s.encrypt(*update.APIKey)
				if err != nil {
					return err
				}
				current.APIKey = encrypted
			}
		}
		if update.BaseURL != nil {
			current.BaseURL = *update.BaseURL
		}
		if update.Model != nil {
			current.Model = *update.Model
		}

		settings.Providers[name] = current
	}

	return s.repo.Upsert(ctx, settings)
}

// WithClients returns a context carrying per-user LLM clients for providers the
// user has configured with their own API key. Providers without a user key fall
// back to the server-level clients.
func (s *SettingsService) WithClients(ctx context.Context, userID string) (context.Context, error) {
	settings, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		return ctx, err
	}

	overrides := map[llm.Provider]llm.Client{}
	for name, p := range settings.Providers {
		key := ""
		if p.APIKey != "" {
			key, _ = s.decrypt(p.APIKey)
		}

		switch name {
		case "openai":
			if key != "" {
				base := p.BaseURL
				if base == "" {
					base = s.cfg.LLM.OpenAIBaseURL
				}
				overrides[llm.ProviderOpenAI] = llm.NewOpenAIClient(key, base)
			}
		case "claude":
			if key != "" {
				overrides[llm.ProviderClaude] = llm.NewClaudeClient(key)
			}
		case "deepseek":
			if key != "" {
				base := p.BaseURL
				if base == "" {
					base = s.cfg.DeepSeek.BaseURL
				}
				model := p.Model
				if model == "" {
					model = s.cfg.DeepSeek.ChatModel
				}
				overrides[llm.ProviderDeepSeek] = llm.NewDeepSeekClient(key, base, model)
			}
		case "ollama":
			base := p.BaseURL
			if base == "" {
				base = s.cfg.Ollama.BaseURL
			}
			model := p.Model
			if model == "" {
				model = s.cfg.Ollama.ChatModel
			}
			overrides[llm.ProviderOllama] = llm.NewOllamaClient(base, model)
		}
	}

	prefs := llm.Preferences{
		DefaultProvider: settings.DefaultProvider,
		DefaultModel:    settings.DefaultModel,
		Models:          map[string]string{},
	}
	for name, p := range settings.Providers {
		if p.Model != "" {
			prefs.Models[name] = p.Model
		}
	}
	ctx = llm.WithPreferences(ctx, prefs)

	return llm.WithClients(ctx, overrides), nil
}

// isPersonalProvider reports whether the user brought their own credentials: a
// saved API key, or for ollama a saved base URL that differs from the server's
// own Ollama (the server's Ollama does not count as personal).
func (s *SettingsService) isPersonalProvider(name string, p models.ProviderSettings) bool {
	if name == "ollama" {
		norm := func(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }
		user := norm(p.BaseURL)
		return user != "" && user != norm(s.cfg.Ollama.BaseURL)
	}
	return p.APIKey != ""
}

// PersonalProviders lists the providers for which the user saved their own key
// (or, for ollama, their own base URL). It does not decrypt anything.
func (s *SettingsService) PersonalProviders(ctx context.Context, userID string) ([]string, error) {
	settings, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, name := range knownProviders {
		if s.isPersonalProvider(name, settings.Providers[name]) {
			out = append(out, name)
		}
	}
	return out, nil
}

func (s *SettingsService) providerView(name string, settings *models.UserSettings) ProviderView {
	user := settings.Providers[name]

	view := ProviderView{
		Model:   firstNonEmpty(user.Model, s.defaultModel(name)),
		BaseURL: firstNonEmpty(user.BaseURL, s.defaultBaseURL(name)),
	}

	userKey := ""
	if user.APIKey != "" {
		userKey, _ = s.decrypt(user.APIKey)
		view.HasUserKey = true
	}

	view.Personal = s.isPersonalProvider(name, user)

	envKey := s.envKey(name)
	effectiveKey := firstNonEmpty(userKey, envKey)
	view.Configured = effectiveKey != "" || (name == "ollama" && s.cfg.Ollama.Enable)
	view.KeyHint = maskKey(effectiveKey)

	return view
}

func (s *SettingsService) envKey(name string) string {
	switch name {
	case "openai":
		return s.cfg.LLM.OpenAIKey
	case "claude":
		return s.cfg.LLM.AnthropicKey
	case "deepseek":
		return s.cfg.DeepSeek.APIKey
	default:
		return ""
	}
}

func (s *SettingsService) defaultModel(name string) string {
	switch name {
	case "openai":
		return firstNonEmpty(s.cfg.LLM.ChatModel, "gpt-4o-mini")
	case "claude":
		return "claude-sonnet-4-20250514"
	case "deepseek":
		return firstNonEmpty(s.cfg.DeepSeek.ChatModel, "deepseek-chat")
	case "ollama":
		return firstNonEmpty(s.cfg.Ollama.ChatModel, "llama3.2")
	default:
		return ""
	}
}

func (s *SettingsService) defaultBaseURL(name string) string {
	switch name {
	case "openai":
		return s.cfg.LLM.OpenAIBaseURL
	case "deepseek":
		return s.cfg.DeepSeek.BaseURL
	case "ollama":
		return s.cfg.Ollama.BaseURL
	default:
		return ""
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func maskKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "••••••••"
	}
	return key[:7] + "…" + key[len(key)-4:]
}

func (s *SettingsService) key() []byte {
	sum := sha256.Sum256([]byte(s.cfg.JWT.Secret))
	return sum[:]
}

func (s *SettingsService) encrypt(plaintext string) (string, error) {
	block, err := aes.NewCipher(s.key())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (s *SettingsService) decrypt(encoded string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(s.key())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("encrypted key is malformed")
	}
	nonce, ciphertext := data[:gcm.NonceSize()], data[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}
