package config

import (
	"os"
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
