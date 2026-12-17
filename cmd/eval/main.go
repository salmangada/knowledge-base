package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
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
	godotenv.Load()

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

	embeddingCfg := service.EmbeddingConfig{
		Model:     cfg.Embedding.Model,
		Dimension: cfg.Embedding.Dimensions,
		BatchSize: cfg.Embedding.BatchSize,
		Pool:      pool,
	}
	if cfg.Ollama.Enable && cfg.LLM.OpenAIKey == "" {
		embeddingCfg.Provider = service.EmbeddingProviderOllama
		embeddingCfg.OllamaBaseURL = cfg.Ollama.BaseURL
		embeddingCfg.Model = cfg.Ollama.EmbeddingModel
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if dim, err := service.DetectOllamaEmbeddingDimension(ctx, cfg.Ollama.BaseURL, cfg.Ollama.EmbeddingModel); err == nil && dim > 0 {
			embeddingCfg.Dimension = dim
		} else {
			embeddingCfg.Dimension = 768
		}
		cancel()
	} else {
		embeddingCfg.Provider = service.EmbeddingProviderOpenAI
		embeddingCfg.OpenAIKey = cfg.LLM.OpenAIKey
		embeddingCfg.OpenAIBaseURL = cfg.LLM.OpenAIBaseURL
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

	report, err := service.RunEval(context.Background(), searchSvc, rerankSvc, dataset, 5, fallbackKBIDs)
	if err != nil {
		log.Fatalf("eval: %v", err)
	}

	out, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(out))
}
