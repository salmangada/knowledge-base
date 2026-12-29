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
	"github.com/salman/knowledge-base/internal/service/websearch"
)

var knownProviders = []string{"openai", "claude", "gemini", "deepseek", "ollama"}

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

// KeyUpdate is a partial update of a single API key: nil leaves it unchanged,
// "" removes it, any other value is encrypted and saved.
type KeyUpdate struct {
	APIKey *string `json:"api_key"`
}

// SearchEngines are the web search engines that take a per-user API key.
var SearchEngines = []string{"tavily", "serpapi", "brave"}

// EmbeddingInfo describes the deployment's embedding setup.
type EmbeddingInfo struct {
	Provider  string
	Model     string
	Dimension int
	NeedsKey  bool
}

type UpdateSettingsRequest struct {
	Embedding       *KeyUpdate                `json:"embedding"`
	Search          map[string]KeyUpdate      `json:"search"`
	DefaultProvider string                    `json:"default_provider"`
	DefaultModel    *string                   `json:"default_model"` // nil leaves it unchanged; "" clears it
	Providers       map[string]ProviderUpdate `json:"providers"`
	// SummarizeDocuments, when present, turns document summaries on or off
	// for the user's future processing.
	SummarizeDocuments *bool `json:"summarize_documents"`
}

type SettingsService struct {
	repo repository.UserSettingsRepository
	cfg  *config.Config
	emb  EmbeddingInfo

	embedder  Embedder
	newSearch func(id, key string) websearch.Provider
}

// Embedder embeds one text; *EmbeddingService satisfies it.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

func NewSettingsService(
	repo repository.UserSettingsRepository,
	cfg *config.Config,
	emb EmbeddingInfo,
) *SettingsService {
	return &SettingsService{repo: repo, cfg: cfg, emb: emb, newSearch: defaultSearchProvider}
}

// SetEmbedder sets the embedder used by TestKey("embedding").
func (s *SettingsService) SetEmbedder(e Embedder) { s.embedder = e }

func defaultSearchProvider(id, key string) websearch.Provider {
	switch id {
	case "tavily":
		return websearch.NewTavily(key, "")
	case "serpapi":
		return websearch.NewSerpAPI(key, "")
	case "brave":
		return websearch.NewBrave(key, "")
	}
	return nil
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

	readiness := s.readinessOf(settings)

	// has_key follows the readiness rule: a saved key counts only when it
	// decrypts.
	embKey, fromProvider := s.embeddingKeyOf(settings)
	embedding := map[string]interface{}{
		"provider":          s.emb.Provider,
		"model":             s.emb.Model,
		"needs_key":         s.emb.NeedsKey,
		"has_key":           embKey != "",
		"key_hint":          maskKey(embKey),
		"from_provider_key": fromProvider,
	}

	keys := s.decryptedSearchKeys(settings)
	search := map[string]interface{}{}
	for _, name := range SearchEngines {
		search[name] = map[string]interface{}{
			"has_key":  keys[name] != "",
			"key_hint": maskKey(keys[name]),
		}
	}
	search["searxng"] = map[string]interface{}{"configured": s.cfg.Research.SearXNGURL != ""}

	return map[string]interface{}{
		"default_provider": settings.DefaultProvider,
		"default_model":    settings.DefaultModel,
		"providers":        providers,
		"embedding":        embedding,
		"search":           search,
		"readiness":        readiness,
		"documents": map[string]interface{}{
			"summarize": settings.SummariesOn(),
			// false when the server has summaries off for everyone
			"summaries_available": s.cfg.KnowledgeBase.SummarizeDocuments,
		},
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
	// Absent leaves it alone, so a single-key save keeps it; "" clears it.
	if req.DefaultModel != nil {
		settings.DefaultModel = strings.TrimSpace(*req.DefaultModel)
	}

	for name, update := range req.Providers {
		current := settings.Providers[name]

		if update.APIKey != nil {
			encrypted, err := s.encryptOrClear(*update.APIKey)
			if err != nil {
				return err
			}
			current.APIKey = encrypted
		}
		if update.BaseURL != nil {
			current.BaseURL = *update.BaseURL
		}
		if update.Model != nil {
			current.Model = *update.Model
		}

		settings.Providers[name] = current
	}

	if req.Embedding != nil && req.Embedding.APIKey != nil {
		v, err := s.encryptOrClear(*req.Embedding.APIKey)
		if err != nil {
			return err
		}
		settings.Embedding.APIKey = v
	}

	for name, update := range req.Search {
		if !isSearchEngine(name) || update.APIKey == nil {
			continue
		}
		v, err := s.encryptOrClear(*update.APIKey)
		if err != nil {
			return err
		}
		if settings.Search == nil {
			settings.Search = map[string]models.SearchSettings{}
		}
		settings.Search[name] = models.SearchSettings{APIKey: v}
	}

	if req.SummarizeDocuments != nil {
		on := *req.SummarizeDocuments
		settings.SummarizeDocuments = &on
	}

	return s.repo.Upsert(ctx, settings)
}

// SummarizeDocuments reports whether the user's documents get summaries at
// ingest (on unless the user turned them off).
func (s *SettingsService) SummarizeDocuments(ctx context.Context, userID string) (bool, error) {
	settings, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		return false, err
	}
	return settings.SummariesOn(), nil
}

func isSearchEngine(name string) bool {
	for _, e := range SearchEngines {
		if e == name {
			return true
		}
	}
	return false
}

// encryptOrClear trims the key and returns "" for a blank input (key removal),
// else the ciphertext. Whitespace-only counts as absent.
func (s *SettingsService) encryptOrClear(plain string) (string, error) {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "", nil
	}
	return s.encrypt(plain)
}

// decryptedEmbeddingKey is the key used for embeddings; see embeddingKeyOf.
func (s *SettingsService) decryptedEmbeddingKey(settings *models.UserSettings) string {
	key, _ := s.embeddingKeyOf(settings)
	return key
}

// embeddingKeyOf returns the embedding key: the one saved for embeddings,
// else, when the server embeds with a chat provider's API (gemini), the
// user's key for that provider. fromProvider marks the second case.
func (s *SettingsService) embeddingKeyOf(settings *models.UserSettings) (key string, fromProvider bool) {
	if settings == nil {
		return "", false
	}
	if key := s.readKey(settings.Embedding.APIKey); key != "" {
		return key, false
	}
	if s.emb.Provider == "gemini" {
		if key := s.readKey(settings.Providers["gemini"].APIKey); key != "" {
			return key, true
		}
	}
	return "", false
}

// readKey decrypts a saved key. A key that cannot be read (for example after a
// JWT_SECRET change) or is blank reads as "" i.e. missing.
func (s *SettingsService) readKey(enc string) string {
	if enc == "" {
		return ""
	}
	key, err := s.decrypt(enc)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(key)
}

func (s *SettingsService) decryptedSearchKeys(settings *models.UserSettings) map[string]string {
	out := map[string]string{}
	if settings == nil {
		return out
	}
	for _, name := range SearchEngines {
		if key := s.readKey(settings.Search[name].APIKey); key != "" {
			out[name] = key
		}
	}
	return out
}

// WithUserKeys returns a context carrying everything the user's own keys unlock:
// LLM clients (only providers the user configured; the server-level Ollama is
// merged in by llm.ResolveContext), the embedding key, a web search registry,
// and model preferences. No key from the environment is ever attached.
func (s *SettingsService) WithUserKeys(ctx context.Context, userID string) (context.Context, error) {
	settings, err := s.repo.GetByUserID(ctx, userID)
	if err != nil {
		return ctx, err
	}

	overrides := map[llm.Provider]llm.Client{}
	for name, p := range settings.Providers {
		key := s.readKey(p.APIKey)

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
		case "gemini":
			if key != "" {
				base := p.BaseURL
				if base == "" {
					base = s.cfg.Gemini.BaseURL
				}
				model := p.Model
				if model == "" {
					model = s.cfg.Gemini.ChatModel
				}
				overrides[llm.ProviderGemini] = llm.NewGeminiClient(key, base, model)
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
	ctx = WithEmbeddingKey(ctx, s.decryptedEmbeddingKey(settings))
	ctx = websearch.WithRegistry(ctx, websearch.ForUser(s.decryptedSearchKeys(settings), s.cfg.Research.SearXNGURL))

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
	return s.readKey(p.APIKey) != ""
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

	view.Configured = userKey != "" ||
		(name == "ollama" && (user.BaseURL != "" || s.cfg.Ollama.Enable))
	view.KeyHint = maskKey(userKey)

	return view
}

func (s *SettingsService) defaultModel(name string) string {
	switch name {
	case "openai":
		return firstNonEmpty(s.cfg.LLM.ChatModel, "gpt-4o-mini")
	case "claude":
		return "claude-sonnet-4-20250514"
	case "gemini":
		return firstNonEmpty(s.cfg.Gemini.ChatModel, llm.DefaultGeminiChatModel)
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
	case "gemini":
		return firstNonEmpty(s.cfg.Gemini.BaseURL, llm.DefaultGeminiBaseURL)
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
