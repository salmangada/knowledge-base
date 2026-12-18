package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func openAIFake(t *testing.T, hits *int32, handler func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hits, 1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newOpenAIEmbedder(baseURL string, needsKey bool) *EmbeddingService {
	return NewEmbeddingService(EmbeddingConfig{
		Provider: EmbeddingProviderOpenAI, BaseURL: baseURL, Model: "m", Dimension: 3, NeedsKey: needsKey,
	})
}

func TestEmbed_NoKey(t *testing.T) {
	var hits int32
	srv := openAIFake(t, &hits, func(w http.ResponseWriter, r *http.Request) {})
	svc := newOpenAIEmbedder(srv.URL, true)
	if _, err := svc.Embed(context.Background(), "hi"); !errors.Is(err, ErrNoEmbeddingKey) {
		t.Fatalf("Embed err = %v", err)
	}
	if _, err := svc.BatchEmbed(context.Background(), []string{"a"}); !errors.Is(err, ErrNoEmbeddingKey) {
		t.Fatalf("BatchEmbed err = %v", err)
	}
	if hits != 0 {
		t.Fatalf("server saw %d requests", hits)
	}
}

func TestEmbed_UsesContextKey(t *testing.T) {
	var hits int32
	var auth string
	srv := openAIFake(t, &hits, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": []float32{1, 2, 3}}},
		})
	})
	svc := newOpenAIEmbedder(srv.URL, true)
	ctx := WithEmbeddingKey(context.Background(), "k-123")
	vec, err := svc.Embed(ctx, "hi")
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer k-123" || len(vec) != 3 {
		t.Fatalf("auth=%q vec=%v", auth, vec)
	}
}

func TestEmbed_RejectedKeyHidesBody(t *testing.T) {
	var hits int32
	srv := openAIFake(t, &hits, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("invalid key sk-secret-xyz"))
	})
	svc := newOpenAIEmbedder(srv.URL, true)
	ctx := WithEmbeddingKey(context.Background(), "k-123")
	for name, call := range map[string]func() error{
		"Embed":      func() error { _, err := svc.Embed(ctx, "hi"); return err },
		"BatchEmbed": func() error { _, err := svc.BatchEmbed(ctx, []string{"hi"}); return err },
	} {
		err := call()
		if !errors.Is(err, ErrEmbeddingKeyRejected) {
			t.Fatalf("%s err = %v", name, err)
		}
		if strings.Contains(err.Error(), "sk-secret") || strings.Contains(err.Error(), "k-123") {
			t.Fatalf("%s leaked: %v", name, err)
		}
	}
}

func TestEmbed_OtherErrorHidesBody(t *testing.T) {
	var hits int32
	srv := openAIFake(t, &hits, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"boom sk-secret-xyz"}}`))
	})
	svc := newOpenAIEmbedder(srv.URL, true)
	_, err := svc.Embed(WithEmbeddingKey(context.Background(), "k"), "hi")
	if err == nil || errors.Is(err, ErrEmbeddingKeyRejected) || strings.Contains(err.Error(), "sk-secret") {
		t.Fatalf("err = %v", err)
	}
}

func TestEmbed_OllamaNeedsNoKey(t *testing.T) {
	var hits int32
	srv := openAIFake(t, &hits, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embeddings" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embedding": []float32{1, 2}})
	})
	svc := NewEmbeddingService(EmbeddingConfig{Provider: EmbeddingProviderOllama, OllamaBaseURL: srv.URL, Model: "nomic", Dimension: 2})
	vec, err := svc.Embed(context.Background(), "hi")
	if err != nil || len(vec) != 2 || hits != 1 {
		t.Fatalf("vec=%v err=%v hits=%d", vec, err, hits)
	}
}

func TestEmbed_KeylessCompatibleServer(t *testing.T) {
	var hits int32
	srv := openAIFake(t, &hits, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": []float32{1, 2, 3}}},
		})
	})
	svc := NewEmbeddingService(EmbeddingConfig{Provider: EmbeddingProviderOpenAICompatible, BaseURL: srv.URL, Model: "m", Dimension: 3, NeedsKey: false})
	if _, err := svc.Embed(context.Background(), "hi"); err != nil || hits != 1 {
		t.Fatalf("err=%v hits=%d", err, hits)
	}
}

func TestEmbeddingInfo(t *testing.T) {
	svc := NewEmbeddingService(EmbeddingConfig{Provider: EmbeddingProviderOpenAI, Model: "m", Dimension: 7, NeedsKey: true})
	want := EmbeddingInfo{Provider: "openai", Model: "m", Dimension: 7, NeedsKey: true}
	if got := svc.Info(); got != want {
		t.Fatalf("got %+v", got)
	}
}
