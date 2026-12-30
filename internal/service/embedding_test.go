package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

func TestBatchEmbed_RetriesRateLimitsAndServerErrors(t *testing.T) {
	defer func(w []time.Duration) { embedRetryWaits = w }(embedRetryWaits)
	embedRetryWaits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}

	reply := func(w http.ResponseWriter, n int) {
		w.Header().Set("Content-Type", "application/json")
		data := make([]string, n)
		for i := range data {
			data[i] = fmt.Sprintf(`{"object":"embedding","index":%d,"embedding":[1,0,0]}`, i)
		}
		fmt.Fprintf(w, `{"object":"list","data":[%s],"model":"m"}`, strings.Join(data, ","))
	}
	for _, tc := range []struct {
		name     string
		statuses []int // returned before a success; 0 = succeed
		hits     int32
		ok       bool
	}{
		{"rate limited twice", []int{429, 429}, 3, true},
		{"server error once", []int{503}, 2, true},
		{"rate limited past the retries", []int{429, 429, 429, 429}, 4, false},
		{"bad request is not retried", []int{400}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits int32
			srv := openAIFake(t, &hits, func(w http.ResponseWriter, r *http.Request) {
				if i := int(atomic.LoadInt32(&hits)) - 1; i < len(tc.statuses) {
					w.WriteHeader(tc.statuses[i])
					_, _ = w.Write([]byte(`{"error":{"message":"slow down"}}`))
					return
				}
				reply(w, 2)
			})
			vecs, err := newOpenAIEmbedder(srv.URL, true).BatchEmbed(WithEmbeddingKey(context.Background(), "k"), []string{"a", "b"})
			if (err == nil) != tc.ok || atomic.LoadInt32(&hits) != tc.hits {
				t.Fatalf("err %v after %d requests, want ok=%v after %d", err, hits, tc.ok, tc.hits)
			}
			if tc.ok && len(vecs) != 2 {
				t.Fatalf("%d vectors", len(vecs))
			}
		})
	}
}

func TestBatchEmbed_UsedUpQuotaIsNotRetried(t *testing.T) {
	defer func(w []time.Duration) { embedRetryWaits = w }(embedRetryWaits)
	embedRetryWaits = []time.Duration{time.Millisecond, time.Millisecond}
	var hits int32
	srv := openAIFake(t, &hits, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`))
	})
	_, err := newOpenAIEmbedder(srv.URL, true).BatchEmbed(WithEmbeddingKey(context.Background(), "k"), []string{"a"})
	if !errors.Is(err, ErrEmbeddingQuota) || !isPermanent(err) || atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("err %v after %d requests, want a permanent quota error after 1", err, hits)
	}
}
