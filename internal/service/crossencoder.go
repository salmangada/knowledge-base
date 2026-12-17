package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"time"
)

// CrossEncoderClient talks to the local cross-encoder reranker service. A
// cross-encoder scores a (query, document) pair jointly, which is more precise
// than a bi-encoder but too slow to run over the whole corpus — so it is only
// used to re-rank the top candidates.
type CrossEncoderClient struct {
	url    string
	client *http.Client
}

func NewCrossEncoderClient(url string) *CrossEncoderClient {
	if url == "" {
		return nil
	}
	return &CrossEncoderClient{
		url:    url,
		client: &http.Client{Timeout: 120 * time.Second},
	}
}

type crossEncoderRequest struct {
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
}

type crossEncoderResponse struct {
	Scores []float64 `json:"scores"`
}

func (c *CrossEncoderClient) Rerank(ctx context.Context, query string, documents []string) ([]float64, error) {
	if c == nil || c.url == "" {
		return nil, fmt.Errorf("cross-encoder is not configured")
	}

	body, err := json.Marshal(crossEncoderRequest{Query: query, Documents: documents})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.url, bytes.NewBuffer(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cross-encoder request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cross-encoder returned status %d", resp.StatusCode)
	}

	var result crossEncoderResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("cross-encoder decode failed: %w", err)
	}
	if len(result.Scores) != len(documents) {
		return nil, fmt.Errorf("cross-encoder returned %d scores for %d documents", len(result.Scores), len(documents))
	}

	// Cross-encoder models return raw logits, not probabilities. Map them to
	// 0..1 with a sigmoid so the downstream composite score and thresholds keep
	// working as expected.
	for i, score := range result.Scores {
		result.Scores[i] = 1.0 / (1.0 + math.Exp(-score))
	}

	return result.Scores, nil
}
