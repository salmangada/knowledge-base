package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/salman/knowledge-base/internal/service/llm"
)

// EmbeddingProviderGemini embeds with the Gemini Developer API
// (models/{model}:batchEmbedContents), the user's key in x-goog-api-key.
const EmbeddingProviderGemini EmbeddingProvider = "gemini"

// geminiEmbedBatch is the most texts sent in one batchEmbedContents call.
const geminiEmbedBatch = 100

// Gemini embeddings are asymmetric: a question and the passage that answers
// it are embedded differently. Embed is only used for search queries and
// BatchEmbed only for document chunks, so each picks its side.
type geminiEmbedTask int

const (
	geminiTaskQuery geminiEmbedTask = iota
	geminiTaskDocument
)

// usesTaskType reports whether the model takes the taskType field
// (gemini-embedding-001 and older). gemini-embedding-2 and later reject it
// and take the task as a text prefix instead.
func geminiUsesTaskType(model string) bool {
	return strings.HasPrefix(model, "gemini-embedding-001") || strings.HasPrefix(model, "text-embedding") || strings.HasPrefix(model, "embedding-")
}

type geminiEmbedRequest struct {
	Model   string `json:"model"`
	Content struct {
		Parts []struct {
			Text string `json:"text"`
		} `json:"parts"`
	} `json:"content"`
	TaskType             string `json:"taskType,omitempty"`
	OutputDimensionality int    `json:"outputDimensionality,omitempty"`
}

func (e *EmbeddingService) geminiRequest(text string, task geminiEmbedTask) geminiEmbedRequest {
	r := geminiEmbedRequest{Model: "models/" + e.model, OutputDimensionality: e.dimension}
	if geminiUsesTaskType(e.model) {
		if task == geminiTaskQuery {
			r.TaskType = "RETRIEVAL_QUERY"
		} else {
			r.TaskType = "RETRIEVAL_DOCUMENT"
		}
	} else if task == geminiTaskQuery {
		text = "task: search result | query: " + text
	} else {
		text = "title: none | text: " + text
	}
	r.Content.Parts = append(r.Content.Parts, struct {
		Text string `json:"text"`
	}{Text: text})
	return r
}

func (e *EmbeddingService) embedGemini(ctx context.Context, texts []string, task geminiEmbedTask) ([][]float32, error) {
	key := embeddingKeyFrom(ctx)
	if key == "" {
		return nil, ErrNoEmbeddingKey
	}
	base := e.baseURL
	if base == "" {
		base = llm.DefaultGeminiBaseURL
	}
	url := strings.TrimRight(base, "/") + "/models/" + e.model + ":batchEmbedContents"

	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += geminiEmbedBatch {
		end := min(start+geminiEmbedBatch, len(texts))
		body := struct {
			Requests []geminiEmbedRequest `json:"requests"`
		}{}
		for _, t := range texts[start:end] {
			body.Requests = append(body.Requests, e.geminiRequest(t, task))
		}
		vectors, err := e.postGeminiEmbed(ctx, url, key, body)
		if err != nil {
			return nil, err
		}
		if len(vectors) != end-start {
			return nil, fmt.Errorf("embedding returned %d vectors for %d texts", len(vectors), end-start)
		}
		out = append(out, vectors...)
	}
	return out, nil
}

func (e *EmbeddingService) postGeminiEmbed(ctx context.Context, url, key string, body any) ([][]float32, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(data)))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, errors.New("embedding failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The error never carries the key or Google's text.
		if ge := llm.GeminiErrorFrom(resp); ge.KeyRejected {
			return nil, ErrEmbeddingKeyRejected
		}
		return nil, &EmbeddingStatusError{Op: "embedding", Status: resp.StatusCode}
	}
	var parsed struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}
	vectors := make([][]float32, len(parsed.Embeddings))
	for i, emb := range parsed.Embeddings {
		if e.dimension > 0 && len(emb.Values) != e.dimension {
			return nil, fmt.Errorf("embedding returned %d dimensions, want %d", len(emb.Values), e.dimension)
		}
		vectors[i] = emb.Values
	}
	return vectors, nil
}
