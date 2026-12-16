package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"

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

type EmbeddingService struct {
	provider  EmbeddingProvider
	openai    *openai.Client
	model     string
	dimension int
	batchSize int
	pool      *ants.Pool
	ollamaURL string
}

type EmbeddingConfig struct {
	Provider      EmbeddingProvider
	OpenAIKey     string
	OpenAIBaseURL string
	OllamaBaseURL string
	Model         string
	Dimension     int
	BatchSize     int
	Pool          *ants.Pool
	// APIKey and BaseURL are used by the OpenAI-compatible provider.
	APIKey  string
	BaseURL string
}

func NewEmbeddingService(cfg EmbeddingConfig) *EmbeddingService {
	svc := &EmbeddingService{
		provider:  cfg.Provider,
		model:     cfg.Model,
		dimension: cfg.Dimension,
		batchSize: cfg.BatchSize,
		pool:      cfg.Pool,
	}

	if cfg.Provider == EmbeddingProviderOpenAI || cfg.Provider == EmbeddingProviderOpenAICompatible {
		apiKey := cfg.OpenAIKey
		if apiKey == "" {
			apiKey = cfg.APIKey
		}
		baseURL := cfg.OpenAIBaseURL
		if baseURL == "" {
			baseURL = cfg.BaseURL
		}
		config := openai.DefaultConfig(apiKey)
		if baseURL != "" {
			config.BaseURL = baseURL
		}
		svc.openai = openai.NewClientWithConfig(config)
	} else if cfg.Provider == EmbeddingProviderOllama {
		svc.ollamaURL = cfg.OllamaBaseURL
	}

	return svc
}

func (e *EmbeddingService) Dimension() int {
	return e.dimension
}

func (e *EmbeddingService) Embed(ctx context.Context, text string) ([]float32, error) {
	if e.provider == EmbeddingProviderOllama {
		return e.embedOllama(ctx, text)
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
	resp, err := e.openai.CreateEmbeddings(ctx, openai.EmbeddingRequest{
		Input: []string{text},
		Model: openai.EmbeddingModel(e.model),
	})
	if err != nil {
		return nil, fmt.Errorf("embedding failed: %w", err)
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
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("ollama error (status %d): %s", resp.StatusCode, string(body))
	}

	var result ollamaEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return result.Embedding, nil
}

func (e *EmbeddingService) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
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
	resp, err := e.openai.CreateEmbeddings(ctx, openai.EmbeddingRequest{
		Input: texts,
		Model: openai.EmbeddingModel(e.model),
	})
	if err != nil {
		return nil, fmt.Errorf("batch embedding failed: %w", err)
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

	batchSize := e.batchSize
	if batchSize <= 0 {
		batchSize = 5
	}

	for i := 0; i < len(texts); i += batchSize {
		end := i + batchSize
		if end > len(texts) {
			end = len(texts)
		}

		batchStart := i
		batch := texts[i:end]
		wg.Add(1)

		err := e.pool.Submit(func() {
			defer wg.Done()

			embeddings, err := e.BatchEmbed(ctx, batch)
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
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
			return nil, fmt.Errorf("failed to submit embedding task: %w", err)
		}
	}

	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	return results, nil
}
