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
)

type geminiEmbedCall struct {
	Requests []struct {
		Model   string `json:"model"`
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
		TaskType             string `json:"taskType"`
		OutputDimensionality int    `json:"outputDimensionality"`
	} `json:"requests"`
}

// geminiEmbedServer answers batchEmbedContents with vectors of size dim and
// records every call.
func geminiEmbedServer(t *testing.T, dim int, calls *[]geminiEmbedCall) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "g-key" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"code":400,"message":"API key not valid.","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`)
			return
		}
		var call geminiEmbedCall
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Errorf("decode: %v", err)
		}
		*calls = append(*calls, call)
		var out struct {
			Embeddings []map[string][]float32 `json:"embeddings"`
		}
		for range call.Requests {
			out.Embeddings = append(out.Embeddings, map[string][]float32{"values": make([]float32, dim)})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newGeminiEmbedder(url, model string, dim int) *EmbeddingService {
	return NewEmbeddingService(EmbeddingConfig{
		Provider: EmbeddingProviderGemini, BaseURL: url, Model: model, Dimension: dim, NeedsKey: true,
	})
}

func TestGeminiEmbed_QueryAndDocumentsDiffer(t *testing.T) {
	var calls []geminiEmbedCall
	srv := geminiEmbedServer(t, 8, &calls)
	e := newGeminiEmbedder(srv.URL, "gemini-embedding-2", 8)
	ctx := WithEmbeddingKey(context.Background(), "g-key")

	if v, err := e.Embed(ctx, "what is kafka"); err != nil || len(v) != 8 {
		t.Fatalf("embed: %v %v", len(v), err)
	}
	if v, err := e.BatchEmbed(ctx, []string{"chunk a", "chunk b"}); err != nil || len(v) != 2 {
		t.Fatalf("batch: %v %v", len(v), err)
	}
	q, d := calls[0].Requests[0], calls[1].Requests[1]
	if q.Content.Parts[0].Text != "task: search result | query: what is kafka" || q.TaskType != "" {
		t.Fatalf("query request %+v", q)
	}
	if d.Content.Parts[0].Text != "title: none | text: chunk b" || d.TaskType != "" {
		t.Fatalf("document request %+v", d)
	}
	if q.Model != "models/gemini-embedding-2" || q.OutputDimensionality != 8 {
		t.Fatalf("model/dimension %+v", q)
	}
}

func TestGeminiEmbed_OlderModelUsesTaskType(t *testing.T) {
	var calls []geminiEmbedCall
	srv := geminiEmbedServer(t, 4, &calls)
	e := newGeminiEmbedder(srv.URL, "gemini-embedding-001", 4)
	ctx := WithEmbeddingKey(context.Background(), "g-key")
	if _, err := e.Embed(ctx, "q"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.BatchEmbed(ctx, []string{"d"}); err != nil {
		t.Fatal(err)
	}
	if r := calls[0].Requests[0]; r.TaskType != "RETRIEVAL_QUERY" || r.Content.Parts[0].Text != "q" {
		t.Fatalf("query %+v", r)
	}
	if r := calls[1].Requests[0]; r.TaskType != "RETRIEVAL_DOCUMENT" || r.Content.Parts[0].Text != "d" {
		t.Fatalf("document %+v", r)
	}
}

func TestGeminiEmbed_SplitsLargeBatches(t *testing.T) {
	var calls []geminiEmbedCall
	srv := geminiEmbedServer(t, 2, &calls)
	e := newGeminiEmbedder(srv.URL, "gemini-embedding-2", 2)
	texts := make([]string, 250)
	for i := range texts {
		texts[i] = fmt.Sprint("chunk ", i)
	}
	vecs, err := e.BatchEmbed(WithEmbeddingKey(context.Background(), "g-key"), texts)
	if err != nil || len(vecs) != 250 {
		t.Fatalf("%d vectors, %v", len(vecs), err)
	}
	if len(calls) != 3 || len(calls[0].Requests) != 100 || len(calls[2].Requests) != 50 {
		t.Fatalf("calls: %d", len(calls))
	}
	if got := calls[2].Requests[49].Content.Parts[0].Text; !strings.HasSuffix(got, "chunk 249") {
		t.Fatalf("order kept: %q", got)
	}
}

func TestGeminiEmbed_Errors(t *testing.T) {
	var calls []geminiEmbedCall
	srv := geminiEmbedServer(t, 8, &calls)

	e := newGeminiEmbedder(srv.URL, "gemini-embedding-2", 8)
	if _, err := e.Embed(context.Background(), "q"); !errors.Is(err, ErrNoEmbeddingKey) {
		t.Fatalf("no key: %v", err)
	}
	_, err := e.Embed(WithEmbeddingKey(context.Background(), "bad"), "q")
	if !errors.Is(err, ErrEmbeddingKeyRejected) {
		t.Fatalf("bad key: %v", err)
	}
	if strings.Contains(err.Error(), "bad") {
		t.Fatalf("error leaks the key: %v", err)
	}

	wrongDim := newGeminiEmbedder(srv.URL, "gemini-embedding-2", 16)
	if _, err := wrongDim.Embed(WithEmbeddingKey(context.Background(), "g-key"), "q"); err == nil || !strings.Contains(err.Error(), "dimensions") {
		t.Fatalf("dimension check: %v", err)
	}

	var hits atomic.Int32
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer down.Close()
	_, err = newGeminiEmbedder(down.URL, "gemini-embedding-2", 8).Embed(WithEmbeddingKey(context.Background(), "g-key"), "q")
	var se *EmbeddingStatusError
	if !errors.As(err, &se) || se.Status != http.StatusServiceUnavailable || hits.Load() != 1 {
		t.Fatalf("status error: %v", err)
	}
}
