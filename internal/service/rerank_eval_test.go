package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

func TestCrossEncoderHealthy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	if !NewCrossEncoderClient(srv.URL + "/rerank").Healthy(context.Background()) {
		t.Fatal("service answering /health should be healthy")
	}
	srv.Close()
	if NewCrossEncoderClient(srv.URL + "/rerank").Healthy(context.Background()) {
		t.Fatal("stopped service should not be healthy")
	}
	var none *CrossEncoderClient // RERANKER_URL empty
	if none.Healthy(context.Background()) {
		t.Fatal("nil client should not be healthy")
	}
}

// The eval's rerank path must never fall back to the chat model: that would be
// one paid call per question.
func TestRerankCrossEncoderOnly_NeverCallsTheModel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	model := &scriptedLLM{replies: []string{"[1, 0]"}}
	svc := NewRerankService(map[llm.Provider]llm.Client{llm.ProviderOpenAI: model},
		NewCrossEncoderClient(srv.URL+"/rerank"), &config.Config{})
	results := []*vectorstore.SearchResult{
		{ChunkID: "a", Content: "alpha passage", Score: 0.9},
		{ChunkID: "b", Content: "beta passage", Score: 0.8},
	}

	if _, err := svc.RerankCrossEncoderOnly(context.Background(), "q", results); !errors.Is(err, ErrNoCrossEncoder) {
		t.Fatalf("err = %v, want ErrNoCrossEncoder", err)
	}
	if len(model.prompts) != 0 {
		t.Fatalf("chat model was called %d times", len(model.prompts))
	}
	if svc.CrossEncoderAvailable(context.Background()) {
		t.Fatal("a 503 on /health should count as unavailable")
	}
}
