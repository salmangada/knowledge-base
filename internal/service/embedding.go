package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/panjf2000/ants/v2"
	openai "github.com/sashabaranov/go-openai"
)

type EmbeddingProvider string

const (
	EmbeddingProviderOpenAI EmbeddingProvider = "openai"
	EmbeddingProviderOllama EmbeddingProvider = "ollama"
	// EmbeddingProviderOpenAICompatible covers any OpenAI-compatible
	// embeddings endpoint (e.g. DeepSeek or a self-hosted gateway).
	EmbeddingProviderOpenAICompatible EmbeddingProvider = "openai-compatible"
)

type embeddingKeyCtx struct{}

// ErrNoEmbeddingKey means the deployment's embeddings need a key and the
// caller's context carries none.
var ErrNoEmbeddingKey = errors.New("Add your embedding key in Settings")

// ErrEmbeddingKeyRejected means the provider answered 401/403 for the key.
var ErrEmbeddingKeyRejected = errors.New("Embedding key was rejected")

// ErrEmbeddingQuota means the provider's quota or credit is used up; it is not retried.
var ErrEmbeddingQuota = errors.New("Your embedding provider says the quota or credit is used up")

// WithEmbeddingKey returns a context carrying the caller's embedding key.
func WithEmbeddingKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, embeddingKeyCtx{}, key)
}

func embeddingKeyFrom(ctx context.Context) string {
	k, _ := ctx.Value(embeddingKeyCtx{}).(string)
	return k
}

type EmbeddingService struct {
	provider  EmbeddingProvider
	model     string
	dimension int
	batchSize int
	pool      *ants.Pool
	ollamaURL string
	baseURL   string
	needsKey  bool
	label     string
}

type EmbeddingConfig struct {
	// ProviderName is the resolved provider (e.g. "deepseek"); shown to users.
	// Defaults to Provider when empty.
	ProviderName  string
	Provider      EmbeddingProvider
	BaseURL       string
	OllamaBaseURL string
	Model         string
	Dimension     int
	BatchSize     int
	Pool          *ants.Pool
	NeedsKey      bool
}

func NewEmbeddingService(cfg EmbeddingConfig) *EmbeddingService {
	return &EmbeddingService{
		provider:  cfg.Provider,
		model:     cfg.Model,
		dimension: cfg.Dimension,
		batchSize: cfg.BatchSize,
		pool:      cfg.Pool,
		ollamaURL: cfg.OllamaBaseURL,
		baseURL:   cfg.BaseURL,
		needsKey:  cfg.NeedsKey,
		label:     firstNonEmpty(cfg.ProviderName, string(cfg.Provider)),
	}
}

func (e *EmbeddingService) Dimension() int {
	return e.dimension
}

// Label names the embedding provider and model, as in "openai/text-embedding-3-small".
func (e *EmbeddingService) Label() string {
	info := e.Info()
	return info.Provider + "/" + info.Model
}

// BatchSize is how many texts one BatchEmbedWithPool task embeds.
func (e *EmbeddingService) BatchSize() int {
	if e.batchSize <= 0 {
		return 5
	}
	return e.batchSize
}

// callsFor is how many provider requests BatchEmbedWithPool makes for n texts.
func (e *EmbeddingService) callsFor(n int) int {
	if e.provider == EmbeddingProviderOllama {
		return n
	}
	size, calls := e.BatchSize(), 0
	for start := 0; start < n; start += size {
		batch := min(size, n-start)
		if e.provider == EmbeddingProviderGemini {
			calls += (batch + geminiEmbedBatch - 1) / geminiEmbedBatch
		} else {
			calls++
		}
	}
	return calls
}

// Info describes the deployment's embedding setup.
func (e *EmbeddingService) Info() EmbeddingInfo {
	return EmbeddingInfo{
		Provider:  firstNonEmpty(e.label, string(e.provider)),
		Model:     e.model,
		Dimension: e.dimension,
		NeedsKey:  e.needsKey,
	}
}

// client builds an OpenAI-style client from the caller's key.
func (e *EmbeddingService) client(ctx context.Context) (*openai.Client, error) {
	key := embeddingKeyFrom(ctx)
	if key == "" && e.needsKey {
		return nil, ErrNoEmbeddingKey
	}
	config := openai.DefaultConfig(key)
	if e.baseURL != "" {
		config.BaseURL = e.baseURL
	}
	return openai.NewClientWithConfig(config), nil
}

// EmbeddingStatusError is a non-2xx answer from the embedding provider other
// than 401/403. Its text carries the status only, never the response body.
type EmbeddingStatusError struct {
	Op     string
	Status int
}

func (e *EmbeddingStatusError) Error() string {
	return fmt.Sprintf("%s failed: provider returned status %d", e.Op, e.Status)
}

// statusError turns a non-2xx status into an error; 402 means the quota is used up.
func statusError(op string, status int) error {
	if status == http.StatusPaymentRequired {
		return ErrEmbeddingQuota
	}
	return &EmbeddingStatusError{Op: op, Status: status}
}

// mapEmbeddingError converts a provider error into one that never carries the
// provider body or the key.
func mapEmbeddingError(op string, err error) error {
	status := 0
	var apiErr *openai.APIError
	var reqErr *openai.RequestError
	switch {
	case errors.As(err, &apiErr):
		status = apiErr.HTTPStatusCode
	case errors.As(err, &reqErr):
		status = reqErr.HTTPStatusCode
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return ErrEmbeddingKeyRejected
	}
	if apiErr != nil && (apiErr.Type == "insufficient_quota" || fmt.Sprint(apiErr.Code) == "insufficient_quota") {
		return ErrEmbeddingQuota
	}
	if status != 0 {
		return statusError(op, status)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%s failed", op)
}

// Embed embeds a search query. (Document text goes through BatchEmbed: some
// providers embed the two differently.)
func (e *EmbeddingService) Embed(ctx context.Context, text string) ([]float32, error) {
	if e.provider == EmbeddingProviderOllama {
		return e.embedOllama(ctx, text)
	}
	if e.provider == EmbeddingProviderGemini {
		vecs, err := e.embedGemini(ctx, []string{text}, geminiTaskQuery)
		if err != nil {
			return nil, err
		}
		return vecs[0], nil
	}
	return e.embedOpenAI(ctx, text)
}

// DetectOllamaEmbeddingDimension asks Ollama for the vector length of the
// configured embedding model so Qdrant collections are always created with
// the correct size (nomic-embed-text is 768, but other models differ).
func DetectOllamaEmbeddingDimension(ctx context.Context, baseURL, model string) (int, error) {
	if baseURL == "" {
		baseURL = "http://localhost:11434"
	}
	if model == "" {
		model = "nomic-embed-text"
	}

	reqBody := ollamaEmbedRequest{Model: model, Prompt: "dimension probe"}
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return 0, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", baseURL+"/api/embeddings", bytes.NewBuffer(jsonData))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("ollama returned status %d: %s", resp.StatusCode, string(body))
	}

	var result ollamaEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return 0, err
	}
	if len(result.Embedding) == 0 {
		return 0, fmt.Errorf("ollama returned an empty embedding")
	}

	return len(result.Embedding), nil
}

func (e *EmbeddingService) embedOpenAI(ctx context.Context, text string) ([]float32, error) {
	client, err := e.client(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := client.CreateEmbeddings(ctx, openai.EmbeddingRequest{
		Input: []string{text},
		Model: openai.EmbeddingModel(e.model),
	})
	if err != nil {
		return nil, mapEmbeddingError("embedding", err)
	}

	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("embedding returned no data")
	}

	return resp.Data[0].Embedding, nil
}

// Ollama embedding request/response types
type ollamaEmbedRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type ollamaEmbedResponse struct {
	Embedding []float32 `json:"embedding"`
}

func (e *EmbeddingService) embedOllama(ctx context.Context, text string) ([]float32, error) {
	reqBody := ollamaEmbedRequest{
		Model:  e.model,
		Prompt: text,
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", e.ollamaURL+"/api/embeddings", bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama error (status %d)", resp.StatusCode)
	}

	var result ollamaEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return result.Embedding, nil
}

// BatchEmbed embeds document text (chunks).
// embedRetryWaits are the pauses between retries of a 429 or 5xx (a variable for tests).
var embedRetryWaits = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second}

// retryableEmbedError reports whether a request may succeed if sent again.
func retryableEmbedError(err error) bool {
	var se *EmbeddingStatusError
	return errors.As(err, &se) && (se.Status == http.StatusTooManyRequests || se.Status >= 500)
}

// BatchEmbed embeds document texts, retrying 429 and 5xx after embedRetryWaits.
func (e *EmbeddingService) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	for attempt := 0; ; attempt++ {
		vecs, err := e.batchEmbedOnce(ctx, texts)
		if err == nil || attempt >= len(embedRetryWaits) || !retryableEmbedError(err) {
			return vecs, err
		}
		addStepCount(ctx, "retries", 1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(embedRetryWaits[attempt]):
		}
	}
}

func (e *EmbeddingService) batchEmbedOnce(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if e.provider == EmbeddingProviderGemini {
		return e.embedGemini(ctx, texts, geminiTaskDocument)
	}

	if e.provider == EmbeddingProviderOllama {
		// Ollama doesn't support batch embedding, so we do it one by one
		results := make([][]float32, len(texts))
		for i, text := range texts {
			emb, err := e.embedOllama(ctx, text)
			if err != nil {
				return nil, err
			}
			results[i] = emb
		}
		return results, nil
	}

	// OpenAI batch embedding
	client, err := e.client(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := client.CreateEmbeddings(ctx, openai.EmbeddingRequest{
		Input: texts,
		Model: openai.EmbeddingModel(e.model),
	})
	if err != nil {
		return nil, mapEmbeddingError("batch embedding", err)
	}

	results := make([][]float32, len(texts))
	for _, d := range resp.Data {
		results[d.Index] = d.Embedding
	}

	return results, nil
}

func (e *EmbeddingService) BatchEmbedWithPool(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}

	results := make([][]float32, len(texts))
	var mu sync.Mutex
	var wg sync.WaitGroup
	var firstErr error

	recordErr := func(err error) {
		if err == nil {
			return
		}
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
	}
	hasFailed := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return firstErr != nil
	}

	batchSize := e.batchSize
	if batchSize <= 0 {
		batchSize = 5
	}

	for i := 0; i < len(texts); i += batchSize {
		// Check before every submission: a worker may have failed while the
		// caller was waiting for the pool to accept the previous batch.
		if err := ctx.Err(); err != nil {
			recordErr(err)
			break
		}
		if hasFailed() {
			break
		}

		end := i + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		batchStart := i
		batch := texts[i:end]
		wg.Add(1)

		err := e.pool.Submit(func() {
			defer wg.Done()

			// Work may have sat in the pool queue while another batch failed
			// or the caller cancelled the operation. Do not make another
			// provider request in either case.
			if err := ctx.Err(); err != nil {
				recordErr(err)
				return
			}
			if hasFailed() {
				return
			}

			embeddings, err := e.BatchEmbed(ctx, batch)
			if err != nil {
				recordErr(err)
				log.Printf("Batch embedding error (offset=%d): %v", batchStart, err)
				return
			}

			mu.Lock()
			for j, emb := range embeddings {
				results[batchStart+j] = emb
			}
			mu.Unlock()
		})
		if err != nil {
			wg.Done()
			recordErr(fmt.Errorf("failed to submit embedding task: %w", err))
			break
		}
	}

	// Always drain tasks accepted by the pool before returning, including
	// when submission itself fails or the context is cancelled.
	wg.Wait()

	mu.Lock()
	err := firstErr
	mu.Unlock()
	if err != nil {
		return nil, err
	}

	return results, nil
}
