package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/panjf2000/ants/v2"
)

func newPoolTestService(t *testing.T, server *httptest.Server, pool *ants.Pool, batchSize int) *EmbeddingService {
	t.Helper()
	return NewEmbeddingService(EmbeddingConfig{
		Provider:  EmbeddingProviderOpenAICompatible,
		BaseURL:   server.URL,
		Model:     "test-model",
		BatchSize: batchSize,
		Pool:      pool,
		NeedsKey:  false,
	})
}

func newTestPool(t *testing.T, size int) *ants.Pool {
	t.Helper()
	pool, err := ants.NewPool(size)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Release)
	return pool
}

func TestBatchEmbedWithPoolStopsAfterFirstFailure(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid key"}}`))
	}))
	t.Cleanup(server.Close)

	service := newPoolTestService(t, server, newTestPool(t, 1), 1)
	_, err := service.BatchEmbedWithPool(context.Background(), []string{"one", "two", "three", "four", "five"})
	if !errors.Is(err, ErrEmbeddingKeyRejected) {
		t.Fatalf("BatchEmbedWithPool error = %v, want ErrEmbeddingKeyRejected", err)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("provider received %d requests, want exactly 1", got)
	}
}

func TestBatchEmbedWithPoolStopsWhenContextIsCanceled(t *testing.T) {
	var hits atomic.Int32
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(started)
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	service := newPoolTestService(t, server, newTestPool(t, 1), 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := service.BatchEmbedWithPool(ctx, []string{"one", "two", "three"})
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("first embedding request did not start")
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("BatchEmbedWithPool error = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("BatchEmbedWithPool did not return after cancellation")
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("provider received %d requests after cancellation, want exactly 1", got)
	}
}

func TestBatchEmbedWithPoolWaitsForAlreadyRunningBatches(t *testing.T) {
	var hits atomic.Int32
	secondStarted := make(chan struct{})
	releaseSecond := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		var request struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if len(request.Input) == 0 {
			http.Error(w, "missing input", http.StatusBadRequest)
			return
		}

		switch request.Input[0] {
		case "fail":
			select {
			case <-secondStarted:
			case <-time.After(3 * time.Second):
				http.Error(w, "second batch never started", http.StatusGatewayTimeout)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid key"}}`))
		case "slow":
			close(secondStarted)
			<-releaseSecond
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"index": 0, "embedding": []float32{1, 2, 3}}},
			})
		default:
			http.Error(w, "unexpected extra batch", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)

	service := newPoolTestService(t, server, newTestPool(t, 2), 1)
	done := make(chan error, 1)
	go func() {
		_, err := service.BatchEmbedWithPool(context.Background(), []string{"fail", "slow", "must-not-run"})
		done <- err
	}()

	select {
	case <-secondStarted:
	case <-time.After(3 * time.Second):
		close(releaseSecond)
		t.Fatal("second in-flight batch did not start")
	}

	select {
	case err := <-done:
		close(releaseSecond)
		t.Fatalf("BatchEmbedWithPool returned before the in-flight batch finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(releaseSecond)
	select {
	case err := <-done:
		if !errors.Is(err, ErrEmbeddingKeyRejected) {
			t.Fatalf("BatchEmbedWithPool error = %v, want ErrEmbeddingKeyRejected", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("BatchEmbedWithPool did not return after the in-flight batch finished")
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("provider received %d requests, want only the two already-running batches", got)
	}
}
