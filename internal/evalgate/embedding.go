package evalgate

import (
	"context"
	"strconv"
	"time"

	"github.com/panjf2000/ants/v2"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/service"
)

// EmbeddingConfig builds the embedding settings the eval commands use from
// the server's own configuration (EMBEDDING_PROVIDER and friends).
func EmbeddingConfig(cfg *config.Config, pool *ants.Pool) service.EmbeddingConfig {
	r := cfg.ResolveEmbedding()
	ec := service.EmbeddingConfig{
		ProviderName: r.Provider,
		Model:        r.Model,
		Dimension:    r.Dimension,
		BatchSize:    cfg.Embedding.BatchSize,
		Pool:         pool,
		NeedsKey:     r.NeedsKey,
		BaseURL:      r.BaseURL,
	}
	switch r.Provider {
	case "ollama":
		ec.Provider = service.EmbeddingProviderOllama
		ec.OllamaBaseURL = r.BaseURL
		ec.BaseURL = ""
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if dim, err := service.DetectOllamaEmbeddingDimension(ctx, r.BaseURL, r.Model); err == nil && dim > 0 {
			ec.Dimension = dim
		} else if ec.Dimension == 0 {
			ec.Dimension = 768
		}
	case "deepseek", "openai-compatible":
		ec.Provider = service.EmbeddingProviderOpenAICompatible
	case "gemini":
		ec.Provider = service.EmbeddingProviderGemini
	default:
		ec.Provider = service.EmbeddingProviderOpenAI
	}
	return ec
}

// ModelName identifies the embedding model in a baseline, e.g.
// "ollama/nomic-embed-text:v1.5@768".
func ModelName(ec service.EmbeddingConfig) string {
	provider := ec.ProviderName
	if provider == "" {
		provider = string(ec.Provider)
	}
	return provider + "/" + ec.Model + "@" + strconv.Itoa(ec.Dimension)
}
