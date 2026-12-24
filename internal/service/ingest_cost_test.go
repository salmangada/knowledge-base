package service

import (
	"context"
	"errors"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// countingQueue records AddLLMCalls on top of queueRepo.
type countingQueue struct {
	*queueRepo
	added map[string]int64
}

func (r *countingQueue) AddLLMCalls(_ context.Context, id string, n int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.added[id] += n
	return nil
}

func TestRunClaimed_RecordsModelCalls(t *testing.T) {
	for _, tc := range []struct {
		name  string
		calls int
		err   error
	}{
		{"success", 3, nil},
		{"failed attempt still counts", 2, errors.New("embedding service timed out")},
		{"no calls records nothing", 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &countingQueue{queueRepo: &queueRepo{renewOK: true, exists: true}, added: map[string]int64{}}
			svc, _ := newQueueService(t, repo.queueRepo)
			svc.docRepo = repo
			model := &scriptedLLM{replies: []string{"a", "b", "c"}}
			svc.process = func(ctx context.Context, d *models.Document) error {
				client := llm.ResolveContext(ctx, map[llm.Provider]llm.Client{llm.ProviderOpenAI: model}, "")
				for i := 0; i < tc.calls; i++ {
					if _, err := client.Chat(ctx, []llm.Message{{Role: "user", Content: "q"}}, llm.Options{}); err != nil {
						t.Fatal(err)
					}
				}
				return tc.err
			}
			svc.runClaimed(context.Background(), &models.Document{ID: "d1", UserID: "A", LeaseToken: "tok", Attempts: 1}, testOpts)
			if got := repo.added["d1"]; got != int64(tc.calls) {
				t.Fatalf("recorded %d model calls, want %d", got, tc.calls)
			}
			if _, called := repo.added["d1"]; tc.calls == 0 && called {
				t.Fatal("no calls must not write a count")
			}
		})
	}
}

type summarySwitch struct {
	fakeUserKeys
	on  bool
	err error
}

func (s summarySwitch) SummarizeDocuments(context.Context, string) (bool, error) { return s.on, s.err }

func TestSummarizeStage_FollowsTheUsersSwitch(t *testing.T) {
	for _, tc := range []struct {
		name      string
		keys      userKeys
		wantCalls int
	}{
		{"switched off", summarySwitch{on: false}, 0},
		{"switched on", summarySwitch{on: true}, 1},
		{"unreadable setting keeps summaries on", summarySwitch{err: errors.New("db down")}, 1},
		{"no settings service", nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &summaryLLM{}
			svc, sums := newSummaryFixture(model, bookChunks("d1", 5, 500, 2))
			svc.keys = tc.keys
			if err := svc.summarizeStage(context.Background(), &models.Document{ID: "d1", UserID: "A", Title: "Guide"}); err != nil {
				t.Fatal(err)
			}
			if len(model.prompts) != tc.wantCalls {
				t.Fatalf("%d model calls, want %d", len(model.prompts), tc.wantCalls)
			}
			if tc.wantCalls == 0 && sums.summaries["d1"] != "" {
				t.Fatal("a summary was saved with summaries off")
			}
		})
	}
}

func TestSettings_SummarySwitch(t *testing.T) {
	svc, repo := newReadinessSvc(t, testConfigWithSummaries(true), EmbeddingInfo{}, nil)
	ctx := context.Background()

	if on, err := svc.SummarizeDocuments(ctx, "u1"); err != nil || !on {
		t.Fatalf("default = %v (%v), want on", on, err)
	}
	off := false
	if err := svc.Save(ctx, "u1", &UpdateSettingsRequest{SummarizeDocuments: &off}); err != nil {
		t.Fatal(err)
	}
	if on, _ := svc.SummarizeDocuments(ctx, "u1"); on {
		t.Fatal("switch did not turn off")
	}
	// A save without the field leaves it alone.
	if err := svc.Save(ctx, "u1", &UpdateSettingsRequest{DefaultProvider: "auto"}); err != nil {
		t.Fatal(err)
	}
	if repo.s.SummariesOn() {
		t.Fatal("an unrelated save turned summaries back on")
	}
	view, err := svc.Get(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	docs := view["documents"].(map[string]interface{})
	if docs["summarize"] != false || docs["summaries_available"] != true {
		t.Fatalf("documents view = %v", docs)
	}
}

func TestCallCounter_CountsChatAndStream(t *testing.T) {
	model := &scriptedLLM{replies: []string{"a"}}
	base := map[llm.Provider]llm.Client{llm.ProviderOpenAI: model}
	ctx, n := llm.WithCallCounter(context.Background())
	client := llm.ResolveContext(ctx, base, "")
	if _, err := client.Chat(ctx, []llm.Message{{Role: "user", Content: "q"}}, llm.Options{}); err != nil {
		t.Fatal(err)
	}
	ch, err := client.ChatStream(ctx, []llm.Message{{Role: "user", Content: "q"}}, llm.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for range ch {
	}
	if n.Load() != 2 {
		t.Fatalf("counted %d calls, want 2", n.Load())
	}
	// A context without a counter is not counted, and does not fail.
	_, _ = llm.ResolveContext(context.Background(), base, "").Chat(context.Background(), []llm.Message{{Role: "user", Content: "q"}}, llm.Options{})
	if n.Load() != 2 {
		t.Fatalf("an uncounted call changed the count to %d", n.Load())
	}
}

func testConfigWithSummaries(on bool) *config.Config {
	cfg := &config.Config{}
	cfg.KnowledgeBase.SummarizeDocuments = on
	return cfg
}
