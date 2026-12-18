package deepresearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

const (
	minQueryLen = 10
	maxQueryLen = 2000
	maxKBs      = 10
	listLimit   = 50
	maxModelLen = 100 // llm_model is VARCHAR(100)
)

// CreateInput is the body of a create request.
type CreateInput struct {
	Query          string   `json:"query"`
	Preset         string   `json:"preset"`
	SourcesMode    string   `json:"sources_mode"`
	KBIDs          []string `json:"kb_ids"`
	SearchProvider string   `json:"search_provider"`
	Provider       string   `json:"provider"`
	Model          string   `json:"model"`
}

// ValidationError is a bad request (HTTP 400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

var (
	ErrNoPersonalKey  = errors.New("Deep research uses your own API key. Add one in Settings.")
	ErrWebUnavailable = errors.New("Web search isn't configured on this server")
	// ErrNotFound is also returned for another user's report so existence is
	// never leaked.
	ErrNotFound = errors.New("report not found")
)

type personalLister interface {
	PersonalProviders(ctx context.Context, userID string) ([]string, error)
}

type kbOwnerLookup interface {
	GetByID(ctx context.Context, id string) (*models.KnowledgeBase, error)
}

// Service validates and starts research runs and serves their results.
type Service struct {
	repo     repository.ResearchReportRepository
	runner   *Runner
	registry *websearch.Registry
	settings personalLister
	kbs      kbOwnerLookup
	cfg      config.DeepResearchConfig
}

func NewService(repo repository.ResearchReportRepository, runner *Runner, registry *websearch.Registry, settings personalLister, kbs kbOwnerLookup, cfg config.DeepResearchConfig) *Service {
	return &Service{repo: repo, runner: runner, registry: registry, settings: settings, kbs: kbs, cfg: cfg}
}

func presetDisplayName(key string) string {
	if key == "" {
		return key
	}
	return strings.ToUpper(key[:1]) + key[1:]
}

// Create validates the input, stores a queued report and starts the run. ctx
// must already carry the user's clients and preferences. It never uses server
// LLM clients.
func (s *Service) Create(ctx context.Context, userID string, in CreateInput) (*models.ResearchReport, error) {
	query := strings.TrimSpace(in.Query)
	if n := utf8.RuneCountInString(query); n < minQueryLen || n > maxQueryLen {
		return nil, &ValidationError{Msg: fmt.Sprintf("Query must be %d-%d characters", minQueryLen, maxQueryLen)}
	}

	presetKey := strings.TrimSpace(in.Preset)
	if presetKey == "" {
		presetKey = "standard"
	}
	preset, ok := s.cfg.Presets[presetKey]
	if !ok {
		keys := make([]string, 0, len(s.cfg.Presets))
		for k := range s.cfg.Presets {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return nil, &ValidationError{Msg: "Unknown preset (use one of: " + strings.Join(keys, ", ") + ")"}
	}

	mode := strings.TrimSpace(in.SourcesMode)
	if mode == "" {
		mode = "web"
	}
	if mode != "web" && mode != "kb" && mode != "both" {
		return nil, &ValidationError{Msg: "sources_mode must be web, kb or both"}
	}

	var kbIDs []string
	if mode == "kb" || mode == "both" {
		seen := map[string]bool{}
		for _, id := range in.KBIDs {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				kbIDs = append(kbIDs, id)
			}
		}
		if len(kbIDs) < 1 || len(kbIDs) > maxKBs {
			return nil, &ValidationError{Msg: fmt.Sprintf("Choose 1-%d knowledge bases", maxKBs)}
		}
		for _, id := range kbIDs {
			kb, err := s.kbs.GetByID(ctx, id)
			if err != nil || kb == nil || kb.UserID != userID {
				if err != nil && !errors.Is(err, repository.ErrNotFound) {
					return nil, err
				}
				return nil, &ValidationError{Msg: "Unknown knowledge base"}
			}
		}
	}

	var web WebSearcher
	searchProvider := ""
	if mode == "web" || mode == "both" {
		p := s.registry.Get(in.SearchProvider)
		if p == nil {
			return nil, ErrWebUnavailable
		}
		web = p
		searchProvider = p.ID()
	}

	personal, err := s.settings.PersonalProviders(ctx, userID)
	if err != nil {
		return nil, err
	}
	client, provider := llm.ResolvePersonal(ctx, personal, in.Provider)
	if client == nil {
		return nil, ErrNoPersonalKey
	}

	model := strings.TrimSpace(in.Model)
	if utf8.RuneCountInString(model) > maxModelLen {
		return nil, &ValidationError{Msg: fmt.Sprintf("Model name must be at most %d characters", maxModelLen)}
	}
	if model == "" {
		if prefs, ok := llm.PreferencesFromContext(ctx); ok {
			model = prefs.Models[string(provider)]
			if model == "" && prefs.DefaultProvider == string(provider) {
				model = prefs.DefaultModel
			}
		}
	}
	numCtx := 0
	if provider == llm.ProviderOllama {
		numCtx = s.cfg.OllamaNumCtx
	}

	kbJSON, err := json.Marshal(append([]string{}, kbIDs...))
	if err != nil {
		return nil, err
	}
	rep := &models.ResearchReport{
		ID: uuid.NewString(), UserID: userID, Query: query, Preset: presetKey,
		SourcesMode: mode, KBIDs: string(kbJSON), SearchProvider: searchProvider,
		LLMProvider: string(provider), LLMModel: model, Status: "queued",
	}
	if err := s.repo.Create(ctx, rep); err != nil {
		return nil, err
	}

	req := Request{
		ReportID: rep.ID, Query: query, Preset: preset, PresetName: presetDisplayName(presetKey),
		SourcesMode: mode, KBIDs: kbIDs, Web: web, LLM: client, Model: model, NumCtx: numCtx,
	}
	if err := s.runner.Start(ctx, rep, req); err != nil {
		// The row never ran; remove it so it does not linger as queued.
		if derr := s.repo.Delete(context.WithoutCancel(ctx), rep.ID); derr != nil {
			slog.Error("deepresearch: delete unstarted report", "report", rep.ID, "error", derr)
		}
		return nil, err
	}
	return rep, nil
}

// List returns the user's newest reports (without bodies).
func (s *Service) List(ctx context.Context, userID string) ([]*models.ResearchReport, error) {
	return s.repo.ListByUserID(ctx, userID, listLimit)
}

// Get returns the report, or ErrNotFound when it is missing or not the user's.
func (s *Service) Get(ctx context.Context, userID, id string) (*models.ResearchReport, error) {
	rep, err := s.repo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if rep.UserID != userID {
		return nil, ErrNotFound
	}
	return rep, nil
}

// Cancel stops an active run; it is a no-op for a finished report.
func (s *Service) Cancel(ctx context.Context, userID, id string) error {
	if _, err := s.Get(ctx, userID, id); err != nil {
		return err
	}
	s.runner.Cancel(id)
	return nil
}

// Delete cancels the run if active, then removes the report (events cascade).
func (s *Service) Delete(ctx context.Context, userID, id string) error {
	if _, err := s.Get(ctx, userID, id); err != nil {
		return err
	}
	s.runner.Cancel(id)
	return s.repo.Delete(ctx, id)
}

// Replay returns the persisted events with seq > after.
func (s *Service) Replay(ctx context.Context, userID, id string, after int) ([]Event, error) {
	if _, err := s.Get(ctx, userID, id); err != nil {
		return nil, err
	}
	return s.replay(ctx, id, after)
}

func (s *Service) replay(ctx context.Context, id string, after int) ([]Event, error) {
	rows, err := s.repo.EventsAfter(ctx, id, after)
	if err != nil {
		return nil, err
	}
	out := make([]Event, 0, len(rows))
	for _, r := range rows {
		out = append(out, Event{Seq: r.Seq, Type: r.Type, Data: json.RawMessage(r.Data)})
	}
	return out, nil
}

// Events subscribes to the live run first, then reads the persisted replay
// (the Runner persists before it publishes). live is nil when the report has no
// running run: the replay is then everything there is. Callers must call stop.
func (s *Service) Events(ctx context.Context, userID, id string, after int) (replay []Event, live <-chan Event, stop func(), err error) {
	if _, err = s.Get(ctx, userID, id); err != nil {
		return nil, nil, func() {}, err
	}
	ch, cancel, ok := s.runner.Subscribe(id)
	replay, err = s.replay(ctx, id, after)
	if err != nil {
		cancel()
		return nil, nil, func() {}, err
	}
	if !ok {
		return replay, nil, func() {}, nil
	}
	return replay, ch, cancel, nil
}
