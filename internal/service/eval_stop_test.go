package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/evaldata"
)

// failingEmbedServer answers every embedding request with status.
func failingEmbedServer(t *testing.T, status int, hits *atomic.Int32) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"error":{"code":%d,"message":"no","status":"RESOURCE_EXHAUSTED"}}`, status)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestEmbed_PaymentRequiredIsUsedUpQuota(t *testing.T) {
	for name, build := range map[string]func(url string) *EmbeddingService{
		"gemini": func(url string) *EmbeddingService { return newGeminiEmbedder(url, "gemini-embedding-2", 3) },
		"openai": func(url string) *EmbeddingService { return newOpenAIEmbedder(url, true) },
	} {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			svc := build(failingEmbedServer(t, http.StatusPaymentRequired, &hits))
			_, err := svc.Embed(WithEmbeddingKey(context.Background(), "k"), "hi")
			if !errors.Is(err, ErrEmbeddingQuota) || !isPermanent(err) {
				t.Fatalf("402 gave %v, want ErrEmbeddingQuota", err)
			}
		})
	}
}

func evalDataset(n int) evaldata.Dataset {
	d := evaldata.Dataset{DefaultKBIDs: []string{"kb"}}
	for i := 0; i < n; i++ {
		d.Queries = append(d.Queries, evaldata.EvalQuery{Query: fmt.Sprintf("question %d", i), Evidence: []string{"x"}})
	}
	return d
}

func TestRunEval_UsedUpQuotaStopsTheRun(t *testing.T) {
	var hits atomic.Int32
	emb := newGeminiEmbedder(failingEmbedServer(t, http.StatusPaymentRequired, &hits), "gemini-embedding-2", 3)
	search := NewSearchService(emb, nil, nil, nil, nil, &config.Config{})

	report, err := RunEval(WithEmbeddingKey(context.Background(), "k"), search, nil, evalDataset(200), 5, nil)
	if report != nil || !errors.Is(err, ErrEmbeddingQuota) || !strings.HasPrefix(err.Error(), "Evaluation stopped: ") {
		t.Fatalf("got report %v, err %v; want the run to stop with the quota error", report, err)
	}
	if n := hits.Load(); n > 8 {
		t.Fatalf("%d embedding requests for a used-up quota, want the run to stop after the first few", n)
	}
}

func TestRunEval_NothingSearchedIsAFailure(t *testing.T) {
	var hits atomic.Int32
	emb := newOpenAIEmbedder(failingEmbedServer(t, http.StatusBadRequest, &hits), true)
	search := NewSearchService(emb, nil, nil, nil, nil, &config.Config{})

	report, err := RunEval(WithEmbeddingKey(context.Background(), "k"), search, nil, evalDataset(3), 5, nil)
	if report != nil || err == nil || !strings.Contains(err.Error(), "No question could be searched: embedding failed: provider returned status 400") {
		t.Fatalf("got report %v, err %v; want a failure naming the error", report, err)
	}
	if hits.Load() != 3 {
		t.Fatalf("%d requests, want each question tried once (a 400 is not shared by every question)", hits.Load())
	}
}
