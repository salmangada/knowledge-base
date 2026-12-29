package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

func sp(s string) *string { return &s }

func TestSave_EmbeddingAndSearchKeys(t *testing.T) {
	svc, repo := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{NeedsKey: true}, nil)
	ctx := context.Background()

	err := svc.Save(ctx, "u1", &UpdateSettingsRequest{
		Embedding: &KeyUpdate{APIKey: sp("sk-embed-secret")},
		Search: map[string]KeyUpdate{
			"tavily": {APIKey: sp("tvly-secret")},
			"bogus":  {APIKey: sp("zzz")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	st := repo.s
	if st.Embedding.APIKey == "" || st.Embedding.APIKey == "sk-embed-secret" {
		t.Fatal("embedding key must be stored encrypted")
	}
	if st.Search["tavily"].APIKey == "" || st.Search["tavily"].APIKey == "tvly-secret" {
		t.Fatal("search key must be stored encrypted")
	}
	if _, ok := st.Search["bogus"]; ok {
		t.Fatal("unknown engine must be ignored")
	}
	if got := svc.decryptedEmbeddingKey(st); got != "sk-embed-secret" {
		t.Fatalf("decrypt embedding: %q", got)
	}
	if got := svc.decryptedSearchKeys(st); len(got) != 1 || got["tavily"] != "tvly-secret" {
		t.Fatalf("decrypt search: %v", got)
	}

	// absent leaves unchanged
	prevEmb, prevTav := st.Embedding.APIKey, st.Search["tavily"].APIKey
	if err := svc.Save(ctx, "u1", &UpdateSettingsRequest{}); err != nil {
		t.Fatal(err)
	}
	if repo.s.Embedding.APIKey != prevEmb || repo.s.Search["tavily"].APIKey != prevTav {
		t.Fatal("absent keys must be unchanged")
	}

	// empty removes
	if err := svc.Save(ctx, "u1", &UpdateSettingsRequest{
		Embedding: &KeyUpdate{APIKey: sp("")},
		Search:    map[string]KeyUpdate{"tavily": {APIKey: sp("")}},
	}); err != nil {
		t.Fatal(err)
	}
	if repo.s.Embedding.APIKey != "" || repo.s.Search["tavily"].APIKey != "" {
		t.Fatal("empty string must remove keys")
	}
}

func TestGet_ResponseShape(t *testing.T) {
	svc, repo := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{Provider: "openai", Model: "m", NeedsKey: true}, nil)
	repo.s.Search = map[string]models.SearchSettings{"tavily": {APIKey: enc(t, svc, "tvly-12345678abcd")}}
	got, err := svc.Get(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	emb := got["embedding"].(map[string]interface{})
	if emb["needs_key"] != true || emb["has_key"] != false || emb["provider"] != "openai" {
		t.Fatalf("embedding: %v", emb)
	}
	search := got["search"].(map[string]interface{})
	tav := search["tavily"].(map[string]interface{})
	if tav["has_key"] != true || tav["key_hint"] == "" || tav["key_hint"] == "tvly-12345678abcd" {
		t.Fatalf("tavily: %v", tav)
	}
	if _, ok := search["searxng"].(map[string]interface{})["configured"]; !ok {
		t.Fatal("searxng configured missing")
	}
	if _, ok := got["readiness"].(Readiness); !ok {
		t.Fatalf("readiness missing: %T", got["readiness"])
	}
}

var deprecatedKeyEnv = []string{
	"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "DEEPSEEK_API_KEY", "EMBEDDING_API_KEY",
	"TAVILY_API_KEY", "SERPAPI_KEY", "BRAVE_API_KEY", "RESEARCH_SEARCH_PROVIDER",
}

// loadEnvConfig sets every deprecated key variable and loads the real config.
func loadEnvConfig(t *testing.T) *config.Config {
	t.Helper()
	for _, name := range deprecatedKeyEnv {
		t.Setenv(name, "env-"+strings.ToLower(name))
	}
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir("../.."); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestGet_NoEnvKeyInHints(t *testing.T) {
	svc, _ := newReadinessSvc(t, loadEnvConfig(t), EmbeddingInfo{}, nil)
	got, err := svc.Get(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	v := got["providers"].(map[string]ProviderView)["openai"]
	if v.Configured || v.KeyHint != "" {
		t.Fatalf("env key leaked into view: %+v", v)
	}
}

func TestWithUserKeys_IgnoresEnvKeys(t *testing.T) {
	svc, _ := newReadinessSvc(t, loadEnvConfig(t), EmbeddingInfo{NeedsKey: true}, nil)
	ctx, err := svc.WithUserKeys(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	if got := llm.ClientsFromContext(ctx); len(got) != 0 {
		t.Fatalf("clients: %v", got)
	}
	if k := embeddingKeyFrom(ctx); k != "" {
		t.Fatalf("embedding key %q", k)
	}
	if !websearch.RegistryFrom(ctx).Empty() {
		t.Fatal("registry must be empty")
	}
}

func TestWithUserKeys_AttachesAll(t *testing.T) {
	svc, _ := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{NeedsKey: true}, func(s *SettingsService, us *models.UserSettings) {
		us.Providers = map[string]models.ProviderSettings{"openai": {APIKey: enc(t, s, "sk-user")}}
		us.Embedding.APIKey = enc(t, s, "sk-embed")
		us.Search = map[string]models.SearchSettings{"brave": {APIKey: enc(t, s, "brave-key")}}
	})
	ctx, err := svc.WithUserKeys(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := llm.ClientsFromContext(ctx)[llm.ProviderOpenAI]; !ok {
		t.Fatal("openai client missing")
	}
	if embeddingKeyFrom(ctx) != "sk-embed" {
		t.Fatal("embedding key missing")
	}
	if p := websearch.RegistryFrom(ctx).Get(""); p == nil || p.ID() != "brave" {
		t.Fatal("brave registry missing")
	}
}

func TestUnreadableOrBlankKeysCountAsMissing(t *testing.T) {
	svc, _ := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{NeedsKey: true}, func(s *SettingsService, us *models.UserSettings) {
		us.Providers = map[string]models.ProviderSettings{
			"openai": {APIKey: "not-decryptable"},
			"claude": {APIKey: enc(t, s, "   ")},
		}
		us.Embedding.APIKey = "not-decryptable"
		us.Search = map[string]models.SearchSettings{"tavily": {APIKey: enc(t, s, " ")}}
	})
	r, err := svc.Readiness(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	if r != (Readiness{}) {
		t.Fatalf("readiness = %+v, want all false", r)
	}
	ctx, _ := svc.WithUserKeys(context.Background(), "u1")
	if len(llm.ClientsFromContext(ctx)) != 0 || embeddingKeyFrom(ctx) != "" || !websearch.RegistryFrom(ctx).Empty() {
		t.Fatal("unreadable keys must not be attached")
	}
}

func TestSave_TrimsKeys(t *testing.T) {
	svc, repo := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{NeedsKey: true}, nil)
	err := svc.Save(context.Background(), "u1", &UpdateSettingsRequest{
		Embedding: &KeyUpdate{APIKey: sp("  sk-x \n")},
		Search:    map[string]KeyUpdate{"brave": {APIKey: sp("   ")}},
		Providers: map[string]ProviderUpdate{"openai": {APIKey: sp(" sk-o ")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if svc.decryptedEmbeddingKey(repo.s) != "sk-x" {
		t.Fatal("embedding key not trimmed")
	}
	if repo.s.Search["brave"].APIKey != "" {
		t.Fatal("whitespace-only must clear")
	}
	if got, _ := svc.decrypt(repo.s.Providers["openai"].APIKey); got != "sk-o" {
		t.Fatalf("provider key %q", got)
	}
}

func TestSettingsTest_NeverEchoesProviderBody(t *testing.T) {
	const secret = "SECRET-PROVIDER-BODY"
	cases := map[int]string{
		http.StatusUnauthorized: "Embedding key was rejected",
		http.StatusForbidden:    "Embedding key was rejected",
		http.StatusBadRequest:   "This key can't use text-embedding-3-small",
		http.StatusNotFound:     "This key can't use text-embedding-3-small",
	}
	for code, want := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":{"message":"` + secret + `"}}`))
		}))

		info := EmbeddingInfo{Provider: "openai", Model: "text-embedding-3-small", Dimension: 3, NeedsKey: true}
		svc, _ := newReadinessSvc(t, &config.Config{}, info, nil)
		svc.SetEmbedder(NewEmbeddingService(EmbeddingConfig{
			Provider: EmbeddingProviderOpenAICompatible, BaseURL: srv.URL, Model: info.Model, Dimension: 3, NeedsKey: true,
		}))
		ok, msg, err := svc.TestKey(context.Background(), "u1", "embedding", sp("sk-bad"))
		srv.Close()
		if err != nil || ok {
			t.Fatalf("%d: ok=%v err=%v", code, ok, err)
		}
		if strings.Contains(msg, secret) || strings.Contains(msg, "sk-bad") {
			t.Fatalf("%d: message leaks: %q", code, msg)
		}
		if msg != want {
			t.Errorf("%d: msg = %q, want %q", code, msg, want)
		}
	}
}

type fakeEmbedder struct{ n int }

func (f fakeEmbedder) Embed(context.Context, string) ([]float32, error) {
	return make([]float32, f.n), nil
}

func TestSettingsTest_EmbeddingDimensionAndSuccess(t *testing.T) {
	svc, _ := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{Model: "m", Dimension: 4, NeedsKey: true}, nil)
	svc.SetEmbedder(fakeEmbedder{3})
	if ok, msg, _ := svc.TestKey(context.Background(), "u1", "embedding", sp("k")); ok || msg != "Wrong vector size" {
		t.Fatalf("ok=%v msg=%q", ok, msg)
	}
	svc.SetEmbedder(fakeEmbedder{4})
	if ok, msg, _ := svc.TestKey(context.Background(), "u1", "embedding", sp("k")); !ok || msg != "" {
		t.Fatalf("ok=%v msg=%q", ok, msg)
	}
	if _, _, err := svc.TestKey(context.Background(), "u1", "nope", nil); !errors.Is(err, ErrUnknownTestTarget) {
		t.Fatalf("err = %v", err)
	}
}

type fakeSearch struct {
	id  string
	err error
	got websearch.Options
}

func (f *fakeSearch) ID() string   { return f.id }
func (f *fakeSearch) Name() string { return f.id }
func (f *fakeSearch) Search(_ context.Context, q string, o websearch.Options) ([]websearch.Result, error) {
	f.got = o
	return nil, f.err
}

func TestSettingsTest_Search(t *testing.T) {
	svc, _ := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{}, nil)
	fs := &fakeSearch{id: "brave"}
	svc.newSearch = func(id, key string) websearch.Provider { return fs }
	for code, want := range map[int]string{
		401: "Brave rejected this key",
		403: "Brave rejected this key",
		422: "Brave rejected this key",
		429: "Brave is unavailable, try again",
		500: "Brave is unavailable, try again",
		503: "Brave is unavailable, try again",
	} {
		fs.err = &websearch.StatusError{Provider: "brave", Status: code}
		ok, msg, err := svc.TestKey(context.Background(), "u1", "brave", sp("bad"))
		if err != nil || ok || msg != want || fs.got.MaxResults != 1 {
			t.Errorf("%d: ok=%v msg=%q (want %q) err=%v opts=%+v", code, ok, msg, want, err, fs.got)
		}
	}
	fs.err = errors.New("brave call: dial tcp SECRET-BODY")
	if _, msg, _ := svc.TestKey(context.Background(), "u1", "brave", sp("k")); strings.Contains(msg, "SECRET") || msg != "Couldn't reach Brave" {
		t.Fatalf("msg: %q", msg)
	}
	fs.err = nil
	if ok, _, _ := svc.TestKey(context.Background(), "u1", "brave", sp("k")); !ok {
		t.Fatal("expected ok")
	}
}

func TestEmbeddingInfo_ReportsResolvedProvider(t *testing.T) {
	e := NewEmbeddingService(EmbeddingConfig{Provider: EmbeddingProviderOpenAICompatible, ProviderName: "deepseek"})
	if got := e.Info().Provider; got != "deepseek" {
		t.Fatalf("provider = %q", got)
	}
}

func TestGet_HasKeyOnlyWhenDecryptable(t *testing.T) {
	svc, repo := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{Provider: "openai", Model: "m", NeedsKey: true}, nil)
	repo.s.Embedding.APIKey = "not-decryptable"
	repo.s.Search = map[string]models.SearchSettings{
		"tavily": {APIKey: "not-decryptable"},
		"brave":  {APIKey: enc(t, svc, "brave-key-12345678")},
	}
	got, err := svc.Get(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	if emb := got["embedding"].(map[string]interface{}); emb["has_key"] != false {
		t.Fatalf("embedding has_key with an undecryptable key: %v", emb)
	}
	search := got["search"].(map[string]interface{})
	if tav := search["tavily"].(map[string]interface{}); tav["has_key"] != false {
		t.Fatalf("tavily has_key with an undecryptable key: %v", tav)
	}
	if brave := search["brave"].(map[string]interface{}); brave["has_key"] != true {
		t.Fatalf("brave: %v", brave)
	}
	if r := got["readiness"].(Readiness); r.Embedding {
		t.Fatalf("readiness must agree with has_key: %+v", r)
	}
}

// TestSave_PartialUpdateKeepsOtherFields pins per-field saving: a request that
// carries only one key must leave the default model and other keys alone, and
// an explicit empty default_model still clears it.
func TestSave_PartialUpdateKeepsOtherFields(t *testing.T) {
	svc, repo := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{NeedsKey: true}, nil)
	ctx := context.Background()
	if err := svc.Save(ctx, "u1", &UpdateSettingsRequest{
		DefaultProvider: "openai",
		DefaultModel:    sp("gpt-4o"),
		Search:          map[string]KeyUpdate{"tavily": {APIKey: sp("tvly-1")}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Save(ctx, "u1", &UpdateSettingsRequest{Embedding: &KeyUpdate{APIKey: sp("sk-e")}}); err != nil {
		t.Fatal(err)
	}
	if repo.s.DefaultProvider != "openai" || repo.s.DefaultModel != "gpt-4o" {
		t.Fatalf("defaults changed by a key-only save: %q %q", repo.s.DefaultProvider, repo.s.DefaultModel)
	}
	if repo.s.Search["tavily"].APIKey == "" {
		t.Fatal("search key lost by an embedding-only save")
	}
	if err := svc.Save(ctx, "u1", &UpdateSettingsRequest{DefaultModel: sp("  ")}); err != nil {
		t.Fatal(err)
	}
	if repo.s.DefaultModel != "" {
		t.Fatalf("explicit blank default_model must clear it, got %q", repo.s.DefaultModel)
	}
}

func TestGeminiKey_ChatAndEmbeddings(t *testing.T) {
	gemini := EmbeddingInfo{Provider: "gemini", Model: "gemini-embedding-2", NeedsKey: true}
	svc, repo := newReadinessSvc(t, &config.Config{}, gemini, func(s *SettingsService, us *models.UserSettings) {
		us.Providers = map[string]models.ProviderSettings{"gemini": {APIKey: enc(t, s, "g-user-key")}}
	})

	ctx, err := svc.WithUserKeys(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := llm.ClientsFromContext(ctx)[llm.ProviderGemini]; !ok || c.Provider() != llm.ProviderGemini {
		t.Fatal("gemini chat client missing")
	}
	if embeddingKeyFrom(ctx) != "g-user-key" {
		t.Fatal("embeddings should use the Gemini key when no embedding key is saved")
	}
	r, err := svc.Readiness(context.Background(), "u1")
	if err != nil || !r.Embedding || !r.PersonalModel {
		t.Fatalf("readiness %+v %v", r, err)
	}
	got, err := svc.Get(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	emb := got["embedding"].(map[string]interface{})
	if emb["has_key"] != true || emb["from_provider_key"] != true {
		t.Fatalf("embedding view %+v", emb)
	}

	// A saved embedding key wins over the provider key.
	repo.s.Embedding.APIKey = enc(t, svc, "g-embed-key")
	ctx, _ = svc.WithUserKeys(context.Background(), "u1")
	if embeddingKeyFrom(ctx) != "g-embed-key" {
		t.Fatal("saved embedding key should win")
	}
	got, _ = svc.Get(context.Background(), "u1")
	if got["embedding"].(map[string]interface{})["from_provider_key"] != false {
		t.Fatal("from_provider_key should be false with a saved embedding key")
	}
}

func TestGeminiKey_NotReusedForOtherEmbeddingProviders(t *testing.T) {
	svc, _ := newReadinessSvc(t, &config.Config{}, EmbeddingInfo{Provider: "openai", NeedsKey: true}, func(s *SettingsService, us *models.UserSettings) {
		us.Providers = map[string]models.ProviderSettings{"gemini": {APIKey: enc(t, s, "g-user-key")}}
	})
	ctx, _ := svc.WithUserKeys(context.Background(), "u1")
	if k := embeddingKeyFrom(ctx); k != "" {
		t.Fatalf("a Gemini key must not be sent to OpenAI embeddings: %q", k)
	}
}
