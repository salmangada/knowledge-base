package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestConfig_DeepResearchLoads(t *testing.T) {
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir("../.."); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	dr := cfg.DeepResearch
	if got := dr.Presets["standard"].Sections; got != 5 {
		t.Errorf("standard sections = %d, want 5", got)
	}
	if dr.Presets["deep"].WordsPerSection != 550 || dr.Presets["quick"].GapQueries != 0 {
		t.Errorf("unexpected presets: %+v", dr.Presets)
	}
	if dr.RunTimeout != 15*time.Minute {
		t.Errorf("RunTimeout = %v", dr.RunTimeout)
	}
	if dr.MaxLLMCalls != 60 || dr.MaxWebSearches != 70 || dr.MaxKBSearches != 150 || dr.MaxPages != 70 ||
		dr.MaxConcurrentRuns != 2 || dr.MaxConcurrentSections != 3 || dr.MaxConcurrentFetches != 6 || dr.OllamaNumCtx != 16384 {
		t.Errorf("unexpected caps: %+v", dr)
	}
}

func loadRepoConfig(t *testing.T) *Config {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir("../.."); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

// The pipeline fills these placeholders (see the fill callers in
// internal/service/deepresearch: plan.go, section.go, assemble.go).
func TestConfig_DeepResearchPromptsHavePlaceholders(t *testing.T) {
	p := loadRepoConfig(t).Prompts
	want := map[string]struct {
		tmpl string
		vars []string
	}{
		"dr_plan":     {p.DRPlan, []string{"Question", "Scout", "Sections", "Queries", "Today"}},
		"dr_notes":    {p.DRNotes, []string{"Goal", "Passages"}},
		"dr_gap":      {p.DRGap, []string{"Goal", "Notes", "MaxQueries"}},
		"dr_section":  {p.DRSection, []string{"Title", "Outline", "Heading", "Goal", "Notes", "Words"}},
		"dr_assemble": {p.DRAssemble, []string{"Title", "Question", "Outline", "Sections"}},
	}
	for name, w := range want {
		if strings.TrimSpace(w.tmpl) == "" {
			t.Errorf("%s is empty", name)
			continue
		}
		for _, v := range w.vars {
			if !strings.Contains(w.tmpl, "{{."+v+"}}") {
				t.Errorf("%s lacks {{.%s}}", name, v)
			}
		}
	}
	if !strings.Contains(p.DRNotes, "30") {
		t.Error("dr_notes must cap the number of notes")
	}
}

func TestDeepResearchConfig_Warnings(t *testing.T) {
	if w := loadRepoConfig(t).DeepResearch.Warnings(); len(w) != 0 {
		t.Fatalf("shipped config warns: %v", w)
	}
	if w := (DeepResearchConfig{}).Warnings(); len(w) < 2 {
		t.Fatalf("empty config: %v", w)
	}
	cfg := loadRepoConfig(t).DeepResearch
	cfg.Presets = map[string]DeepResearchPreset{"standard": {Sections: 5}}
	cfg.MaxLLMCalls = 0
	w := strings.Join(cfg.Warnings(), "\n")
	for _, s := range []string{"quick", "deep", "standard", "max_llm_calls"} {
		if !strings.Contains(w, s) {
			t.Errorf("warnings miss %q:\n%s", s, w)
		}
	}
}

func TestResolveEmbedding_AutoIsOpenAI(t *testing.T) {
	cfg := &Config{}
	cfg.Ollama.Enable = true
	cfg.Embedding = EmbeddingConfig{Provider: "auto", Dimensions: 1536, Model: "text-embedding-3-small", RequiresKey: true}
	r := cfg.ResolveEmbedding()
	if r.Provider != "openai" || r.Dimension != 1536 || !r.NeedsKey {
		t.Fatalf("got %+v", r)
	}
	cfg.Embedding.Provider = ""
	if cfg.ResolveEmbedding().Provider != "openai" {
		t.Fatal("empty should be openai")
	}
}

func TestResolveEmbedding_Table(t *testing.T) {
	base := func(p string, req bool) *Config {
		c := &Config{}
		c.Embedding = EmbeddingConfig{Provider: p, Model: "m", Dimensions: 1024, BaseURL: "http://emb", RequiresKey: req}
		c.Ollama = OllamaConfig{BaseURL: "http://ol", EmbeddingModel: "nomic"}
		c.LLM.OpenAIBaseURL = "http://oai"
		return c
	}
	cases := []struct {
		name string
		cfg  *Config
		want ResolvedEmbedding
	}{
		{"openai", base("openai", true), ResolvedEmbedding{"openai", "m", "http://oai", 1024, true}},
		{"ollama ignores requires-key", base("ollama", true), ResolvedEmbedding{"ollama", "nomic", "http://ol", 1024, false}},
		{"deepseek", base("deepseek", false), ResolvedEmbedding{"deepseek", "m", "https://api.deepseek.com/v1", 1024, true}},
		{"compatible keyed", base("openai-compatible", true), ResolvedEmbedding{"openai-compatible", "m", "http://emb", 1024, true}},
		{"compatible keyless", base("openai-compatible", false), ResolvedEmbedding{"openai-compatible", "m", "http://emb", 1024, false}},
		{"gemini", func() *Config {
			c := base("gemini", false)
			c.Gemini = GeminiConfig{BaseURL: "http://gem", EmbeddingModel: "gemini-embedding-2"}
			return c
		}(), ResolvedEmbedding{"gemini", "gemini-embedding-2", "http://gem", 1024, true}},
	}
	for _, c := range cases {
		if got := c.cfg.ResolveEmbedding(); got != c.want {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
	}
}

func TestDeprecatedKeyWarnings(t *testing.T) {
	env := map[string]string{"TAVILY_API_KEY": "secret-1", "OPENAI_API_KEY": "secret-2"}
	got := DeprecatedKeyWarnings(func(k string) string { return env[k] })
	want := []string{
		"OPENAI_API_KEY is ignored: keys are now saved per user in Settings",
		"TAVILY_API_KEY is ignored: keys are now saved per user in Settings",
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v", got)
	}
	if len(DeprecatedKeyWarnings(func(string) string { return "" })) != 0 {
		t.Fatal("expected no warnings")
	}
}

func TestEmbeddingRequiresKey_ParseBool(t *testing.T) {
	for v, want := range map[string]bool{"": true, "true": true, "TRUE": true, "False": false, "false": false, "0": false, "1": true, "banana": true} {
		t.Setenv("EMBEDDING_REQUIRES_KEY", v)
		if got := envBool("EMBEDDING_REQUIRES_KEY", true); got != want {
			t.Errorf("%q: got %v want %v", v, got, want)
		}
	}
}

func TestEmbeddingWarnings_AutoWithOllama(t *testing.T) {
	const want = "EMBEDDING_PROVIDER=auto now means openai; set EMBEDDING_PROVIDER=ollama if you embed with Ollama"
	cases := []struct {
		provider string
		ollama   bool
		warn     bool
	}{
		{"", true, true},
		{"auto", true, true},
		{" AUTO ", true, true},
		{"", false, false},
		{"auto", false, false},
		{"ollama", true, false},
		{"openai", true, false},
	}
	for _, c := range cases {
		cfg := &Config{}
		cfg.Embedding.Provider = c.provider
		cfg.Ollama.Enable = c.ollama
		got := cfg.EmbeddingWarnings()
		if c.warn && (len(got) != 1 || got[0] != want) {
			t.Errorf("provider=%q ollama=%v: got %v, want one warning", c.provider, c.ollama, got)
		}
		if !c.warn && len(got) != 0 {
			t.Errorf("provider=%q ollama=%v: got %v, want none", c.provider, c.ollama, got)
		}
	}
}
