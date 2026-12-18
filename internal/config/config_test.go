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
