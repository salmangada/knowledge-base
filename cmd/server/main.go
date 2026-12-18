package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"github.com/panjf2000/ants/v2"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/database"
	"github.com/salman/knowledge-base/internal/handler"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/router"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/deepresearch"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
	"github.com/salman/knowledge-base/internal/service/websearch/fetch"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

func main() {
	// Load .env file if present
	godotenv.Load()

	// 1. Load config
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// 2. Initialize database
	db, err := database.InitDB(&cfg.DB)
	if err != nil {
		log.Fatalf("Failed to init database: %v", err)
	}

	// 3. Initialize goroutine pool for embeddings
	pool, err := ants.NewPool(cfg.Embedding.ConcurrencyPool, ants.WithPreAlloc(true))
	if err != nil {
		log.Fatalf("Failed to create goroutine pool: %v", err)
	}
	defer pool.Release()

	// 4. Initialize external service clients
	docReaderClient := service.NewDocReaderClient(cfg.DocReader.Addr)

	qdrantStore, err := vectorstore.NewQdrantStore(cfg.Qdrant.Host, cfg.Qdrant.Port, cfg.Qdrant.Collection)
	if err != nil {
		log.Fatalf("Failed to connect to Qdrant: %v", err)
	}
	defer qdrantStore.Close()

	var neo4jStore *vectorstore.Neo4jStore
	if cfg.Neo4j.Enable {
		neo4jStore, err = vectorstore.NewNeo4jStore(cfg.Neo4j.URI, cfg.Neo4j.Username, cfg.Neo4j.Password)
		if err != nil {
			log.Printf("Warning: Neo4j not available: %v", err)
		} else {
			defer neo4jStore.Close(context.Background())
		}
	}

	// 5. Initialize LLM clients
	llmClients := make(map[llm.Provider]llm.Client)

	if cfg.LLM.OpenAIKey != "" {
		openaiClient := llm.NewOpenAIClient(cfg.LLM.OpenAIKey, cfg.LLM.OpenAIBaseURL)
		llmClients[llm.ProviderOpenAI] = openaiClient
		log.Println("OpenAI client initialized")
	}

	if cfg.LLM.AnthropicKey != "" {
		claudeClient := llm.NewClaudeClient(cfg.LLM.AnthropicKey)
		llmClients[llm.ProviderClaude] = claudeClient
		log.Println("Claude client initialized")
	}

	if cfg.DeepSeek.APIKey != "" {
		deepSeekClient := llm.NewDeepSeekClient(cfg.DeepSeek.APIKey, cfg.DeepSeek.BaseURL, cfg.DeepSeek.ChatModel)
		llmClients[llm.ProviderDeepSeek] = deepSeekClient
		log.Printf("DeepSeek client initialized (model: %s)", cfg.DeepSeek.ChatModel)
	}

	if cfg.Ollama.Enable {
		ollamaClient := llm.NewOllamaClient(cfg.Ollama.BaseURL, cfg.Ollama.ChatModel)
		llmClients[llm.ProviderOllama] = ollamaClient
		log.Printf("Ollama client initialized (model: %s)", cfg.Ollama.ChatModel)
	}

	if len(llmClients) == 0 {
		log.Println("Warning: No LLM configured. Set OPENAI_API_KEY, ANTHROPIC_API_KEY, or OLLAMA_ENABLE=true")
	}

	// 6. Initialize embedding service
	embeddingCfg := buildEmbeddingConfig(cfg, pool)
	embeddingSvc := service.NewEmbeddingService(embeddingCfg)

	// 7. Initialize repositories
	userRepo := repository.NewUserRepository(db)
	docRepo := repository.NewDocumentRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	messageRepo := repository.NewMessageRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)
	resumeProfileRepo := repository.NewResumeProfileRepository(db)
	userSettingsRepo := repository.NewUserSettingsRepository(db)
	evalJobRepo := repository.NewEvalJobRepository(db)
	researchReportRepo := repository.NewResearchReportRepository(db)

	// 8. Initialize services
	// Get a default LLM client for non-chat uses (entity extraction, reranking)
	var defaultLLM llm.Client
	if client, ok := llmClients[llm.ProviderOpenAI]; ok {
		defaultLLM = client
	} else if client, ok := llmClients[llm.ProviderClaude]; ok {
		defaultLLM = client
	} else if client, ok := llmClients[llm.ProviderDeepSeek]; ok {
		defaultLLM = client
	} else if client, ok := llmClients[llm.ProviderOllama]; ok {
		defaultLLM = client
	}

	searchSvc := service.NewSearchService(embeddingSvc, qdrantStore, neo4jStore, chunkRepo, resumeProfileRepo, cfg)
	crossEncoder := service.NewCrossEncoderClient(cfg.Reranker.URL)
	if crossEncoder != nil {
		log.Printf("Cross-encoder reranker enabled: %s", cfg.Reranker.URL)
	} else {
		log.Println("Cross-encoder reranker disabled (RERANKER_URL is empty)")
	}
	rerankSvc := service.NewRerankService(llmClients, crossEncoder, cfg)
	docSvc := service.NewDocumentService(docRepo, chunkRepo, kbRepo, resumeProfileRepo, docReaderClient, embeddingSvc, qdrantStore, neo4jStore, defaultLLM, cfg)
	chatSvc := service.NewChatService(searchSvc, rerankSvc, llmClients, messageRepo, sessionRepo, chunkRepo, docRepo, kbRepo, resumeProfileRepo, cfg)
	settingsSvc := service.NewSettingsService(userSettingsRepo, cfg)

	// 9. Initialize handlers
	authHandler := handler.NewAuthHandler(userRepo, handler.AuthConfig{
		JWTSecret: cfg.JWT.Secret,
		JWTExpiry: cfg.JWT.Expiry.String(),
	})
	docHandler := handler.NewDocumentHandler(docSvc)
	chatHandler := handler.NewChatHandler(chatSvc, settingsSvc)
	searchHandler := handler.NewSearchHandler(searchSvc)
	kbHandler := handler.NewKnowledgeBaseHandler(kbRepo, resumeProfileRepo)
	settingsHandler := handler.NewSettingsHandler(settingsSvc)
	evalHandler := handler.NewEvalHandler(searchSvc, kbRepo, rerankSvc, evalJobRepo)

	// 10. Initialize research feature (routes are always on; web search is optional)
	registry := websearch.NewRegistry(cfg.Research)
	if registry.Empty() {
		log.Println("Web search not configured")
	} else {
		log.Printf("Web search providers: %v", registry.List())
	}
	researchSvc := service.NewResearchService(registry, llmClients, cfg)
	researchHandler := handler.NewResearchHandler(researchSvc, settingsSvc, registry)

	for _, w := range cfg.DeepResearch.Warnings() {
		log.Printf("Warning: deep research config: %s", w)
	}
	pipeline := &deepresearch.Pipeline{
		KB:         deepresearch.NewKBSearcher(searchSvc, docRepo, kbRepo),
		Ranker:     deepresearch.NewRanker(crossEncoder), // typed-nil is safe: falls back to BM25
		Fetcher:    fetch.New(fetch.Options{}),
		Prompts:    cfg.Prompts,
		Limits:     cfg.DeepResearch,
		RetryDelay: 2 * time.Second,
		Now:        time.Now,
	}
	drRunner := deepresearch.NewRunner(researchReportRepo, pipeline, cfg.DeepResearch)
	drService := deepresearch.NewService(researchReportRepo, drRunner, registry, settingsSvc, kbRepo, cfg.DeepResearch)
	deepResearchHandler := handler.NewDeepResearchHandler(drService, settingsSvc)

	// 11. Setup router
	r := router.NewRouter(
		cfg.JWT.Secret,
		authHandler,
		docHandler,
		chatHandler,
		searchHandler,
		kbHandler,
		researchHandler,
		settingsHandler,
		evalHandler,
		deepResearchHandler,
	)

	// 12. Create upload directory
	os.MkdirAll(cfg.Storage.UploadDir, 0755)

	if err := drRunner.RecoverOnStartup(context.Background()); err != nil {
		log.Printf("Warning: deep research recovery failed: %v", err)
	}

	// 13. Start server with graceful shutdown
	srv := &http.Server{
		Addr:    fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port),
		Handler: r,
	}

	go func() {
		log.Printf("Server starting on %s:%d", cfg.Server.Host, cfg.Server.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed: %v", err)
		}
	}()

	// Wait for interrupt signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// End deep research runs first: each gets a terminal event, so open event
	// streams close and srv.Shutdown isn't held up by them.
	drCtx, drCancel := context.WithTimeout(ctx, 10*time.Second)
	if err := drRunner.Shutdown(drCtx); err != nil {
		log.Printf("Warning: deep research shutdown: %v", err)
	}
	drCancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	if docReaderClient != nil {
		docReaderClient.Close()
	}

	log.Println("Server exited gracefully")
}

func buildEmbeddingConfig(cfg *config.Config, pool *ants.Pool) service.EmbeddingConfig {
	provider := strings.ToLower(strings.TrimSpace(cfg.Embedding.Provider))

	// "auto" (or empty) keeps the previous behaviour: Ollama when it is
	// enabled and no OpenAI key is configured, otherwise OpenAI.
	if provider == "" || provider == "auto" {
		if cfg.Ollama.Enable && cfg.LLM.OpenAIKey == "" {
			provider = "ollama"
		} else {
			provider = "openai"
		}
	}

	embeddingCfg := service.EmbeddingConfig{
		Model:     cfg.Embedding.Model,
		Dimension: cfg.Embedding.Dimensions,
		BatchSize: cfg.Embedding.BatchSize,
		Pool:      pool,
	}

	switch provider {
	case "ollama":
		embeddingCfg.Provider = service.EmbeddingProviderOllama
		embeddingCfg.OllamaBaseURL = cfg.Ollama.BaseURL
		embeddingCfg.Model = cfg.Ollama.EmbeddingModel

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		dimension, err := service.DetectOllamaEmbeddingDimension(ctx, cfg.Ollama.BaseURL, cfg.Ollama.EmbeddingModel)
		cancel()
		if err == nil && dimension > 0 {
			embeddingCfg.Dimension = dimension
			log.Printf("Using Ollama for embeddings (model: %s, dimension: %d)", cfg.Ollama.EmbeddingModel, dimension)
		} else {
			fallback := cfg.Embedding.Dimensions
			if fallback == 1536 {
				fallback = 768
			}
			embeddingCfg.Dimension = fallback
			log.Printf("Warning: could not detect Ollama embedding dimension (%v); using %d", err, fallback)
		}
	case "deepseek":
		embeddingCfg.Provider = service.EmbeddingProviderOpenAICompatible
		embeddingCfg.BaseURL = "https://api.deepseek.com/v1"
		embeddingCfg.APIKey = cfg.DeepSeek.APIKey
		if embeddingCfg.APIKey == "" {
			embeddingCfg.APIKey = cfg.Embedding.APIKey
		}
		log.Printf("Using DeepSeek-compatible embeddings endpoint (model: %s)", cfg.Embedding.Model)
	case "openai-compatible":
		embeddingCfg.Provider = service.EmbeddingProviderOpenAICompatible
		embeddingCfg.BaseURL = cfg.Embedding.BaseURL
		embeddingCfg.APIKey = cfg.Embedding.APIKey
		log.Printf("Using OpenAI-compatible embeddings endpoint (model: %s)", cfg.Embedding.Model)
	default:
		embeddingCfg.Provider = service.EmbeddingProviderOpenAI
		embeddingCfg.OpenAIKey = cfg.LLM.OpenAIKey
		embeddingCfg.OpenAIBaseURL = cfg.LLM.OpenAIBaseURL
		log.Printf("Using OpenAI for embeddings (model: %s)", cfg.Embedding.Model)
	}

	return embeddingCfg
}
