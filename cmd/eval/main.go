package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"
	"github.com/panjf2000/ants/v2"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/database"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

func main() {
	embKey := flag.String("embedding-key", "", "embedding API key (default: $OPENAI_API_KEY)")
	llmKey := flag.String("llm-key", "", "OpenAI chat API key for reranking and rewriting (default: $OPENAI_API_KEY)")
	flag.Parse()

	godotenv.Load()
	if *embKey == "" {
		*embKey = os.Getenv("OPENAI_API_KEY")
	}
	if *llmKey == "" {
		*llmKey = os.Getenv("OPENAI_API_KEY")
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	db, err := database.InitDB(&cfg.DB)
	if err != nil {
		log.Fatalf("database: %v", err)
	}

	pool, err := ants.NewPool(cfg.Embedding.ConcurrencyPool)
	if err != nil {
		log.Fatalf("pool: %v", err)
	}
	defer pool.Release()

	qdrant, err := vectorstore.NewQdrantStore(cfg.Qdrant.Host, cfg.Qdrant.Port, cfg.Qdrant.Collection)
	if err != nil {
		log.Fatalf("qdrant: %v", err)
	}
	defer qdrant.Close()

	r := cfg.ResolveEmbedding()
	embeddingCfg := service.EmbeddingConfig{
		Model:     r.Model,
		Dimension: r.Dimension,
		BatchSize: cfg.Embedding.BatchSize,
		Pool:      pool,
		NeedsKey:  r.NeedsKey,
		BaseURL:   r.BaseURL,
	}
	switch r.Provider {
	case "ollama":
		embeddingCfg.Provider = service.EmbeddingProviderOllama
		embeddingCfg.OllamaBaseURL = r.BaseURL
		embeddingCfg.BaseURL = ""
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if dim, err := service.DetectOllamaEmbeddingDimension(ctx, r.BaseURL, r.Model); err == nil && dim > 0 {
			embeddingCfg.Dimension = dim
		} else {
			embeddingCfg.Dimension = 768
		}
		cancel()
	case "deepseek", "openai-compatible":
		embeddingCfg.Provider = service.EmbeddingProviderOpenAICompatible
	case "gemini":
		embeddingCfg.Provider = service.EmbeddingProviderGemini
	default:
		embeddingCfg.Provider = service.EmbeddingProviderOpenAI
	}
	embeddingSvc := service.NewEmbeddingService(embeddingCfg)

	chunkRepo := repository.NewChunkRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)
	resumeProfileRepo := repository.NewResumeProfileRepository(db)
	searchSvc := service.NewSearchService(embeddingSvc, qdrant, nil, chunkRepo, resumeProfileRepo, cfg)

	crossEncoder := service.NewCrossEncoderClient(cfg.Reranker.URL)
	var rerankSvc *service.RerankService
	if crossEncoder != nil {
		rerankSvc = service.NewRerankService(map[llm.Provider]llm.Client{}, crossEncoder, cfg)
	}

	dataset, err := evaldata.Load()
	if err != nil {
		log.Fatalf("dataset: %v", err)
	}

	fallbackKBIDs, _ := kbRepo.ListAllIDs(context.Background())

	evalCtx := service.WithEmbeddingKey(context.Background(), *embKey)
	if *llmKey != "" {
		evalCtx = llm.WithClients(evalCtx, map[llm.Provider]llm.Client{
			llm.ProviderOpenAI: llm.NewOpenAIClient(*llmKey, cfg.LLM.OpenAIBaseURL),
		})
	}
	report, err := service.RunEval(evalCtx, searchSvc, rerankSvc, dataset, 5, fallbackKBIDs)
	if err != nil {
		log.Fatalf("eval: %v", err)
	}

	out, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(out))
}
