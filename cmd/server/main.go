package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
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
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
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
	docReaderClient, err := service.NewDocReaderClient(cfg.DocReader.Addr)
	if err != nil {
		log.Printf("Warning: DocReader not available at %s: %v", cfg.DocReader.Addr, err)
		log.Println("Document parsing will not work until DocReader is running")
	}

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

	if cfg.Ollama.Enable {
		ollamaClient := llm.NewOllamaClient(cfg.Ollama.BaseURL, cfg.Ollama.ChatModel)
		llmClients[llm.ProviderOllama] = ollamaClient
		log.Printf("Ollama client initialized (model: %s)", cfg.Ollama.ChatModel)
	}

	if len(llmClients) == 0 {
		log.Println("Warning: No LLM configured. Set OPENAI_API_KEY, ANTHROPIC_API_KEY, or OLLAMA_ENABLE=true")
	}

	// 6. Initialize embedding service
	var embeddingCfg service.EmbeddingConfig
	if cfg.Ollama.Enable && cfg.LLM.OpenAIKey == "" {
		// Use Ollama for embeddings if enabled and no OpenAI key
		embeddingCfg = service.EmbeddingConfig{
			Provider:      service.EmbeddingProviderOllama,
			OllamaBaseURL: cfg.Ollama.BaseURL,
			Model:         cfg.Ollama.EmbeddingModel,
			Dimension:     cfg.Embedding.Dimensions,
			BatchSize:     cfg.Embedding.BatchSize,
			Pool:          pool,
		}
		log.Printf("Using Ollama for embeddings (model: %s)", cfg.Ollama.EmbeddingModel)
	} else {
		// Use OpenAI for embeddings (default)
		embeddingCfg = service.EmbeddingConfig{
			Provider:      service.EmbeddingProviderOpenAI,
			OpenAIKey:     cfg.LLM.OpenAIKey,
			OpenAIBaseURL: cfg.LLM.OpenAIBaseURL,
			Model:         cfg.Embedding.Model,
			Dimension:     cfg.Embedding.Dimensions,
			BatchSize:     cfg.Embedding.BatchSize,
			Pool:          pool,
		}
		log.Println("Using OpenAI for embeddings")
	}
	embeddingSvc := service.NewEmbeddingService(embeddingCfg)

	// 7. Initialize repositories
	userRepo := repository.NewUserRepository(db)
	docRepo := repository.NewDocumentRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	messageRepo := repository.NewMessageRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)

	// 8. Initialize services
	// Get a default LLM client for non-chat uses (entity extraction, reranking)
	var defaultLLM llm.Client
	if client, ok := llmClients[llm.ProviderOpenAI]; ok {
		defaultLLM = client
	} else if client, ok := llmClients[llm.ProviderClaude]; ok {
		defaultLLM = client
	} else if client, ok := llmClients[llm.ProviderOllama]; ok {
		defaultLLM = client
	}

	searchSvc := service.NewSearchService(embeddingSvc, qdrantStore, neo4jStore, cfg)
	rerankSvc := service.NewRerankService(defaultLLM, cfg)
	docSvc := service.NewDocumentService(docRepo, chunkRepo, kbRepo, docReaderClient, embeddingSvc, qdrantStore, neo4jStore, defaultLLM, cfg)
	chatSvc := service.NewChatService(searchSvc, rerankSvc, llmClients, messageRepo, sessionRepo, cfg)

	// 9. Initialize handlers
	authHandler := handler.NewAuthHandler(userRepo, handler.AuthConfig{
		JWTSecret: cfg.JWT.Secret,
		JWTExpiry: cfg.JWT.Expiry.String(),
	})
	docHandler := handler.NewDocumentHandler(docSvc)
	chatHandler := handler.NewChatHandler(chatSvc)
	searchHandler := handler.NewSearchHandler(searchSvc)
	kbHandler := handler.NewKnowledgeBaseHandler(kbRepo)

	// 10. Initialize research feature (optional - requires search API key)
	var researchHandler *handler.ResearchHandler
	if cfg.Research.TavilyAPIKey != "" || cfg.Research.SerpAPIKey != "" {
		webSearcher, err := websearch.NewSearcher(cfg.Research)
		if err != nil {
			log.Printf("Warning: Research feature disabled: %v", err)
		} else {
			researchSvc := service.NewResearchService(webSearcher, llmClients, cfg)
			researchHandler = handler.NewResearchHandler(researchSvc)
			log.Printf("Research chat enabled (provider: %s)", cfg.Research.SearchProvider)
		}
	}

	// 11. Setup router
	r := router.NewRouter(
		cfg.JWT.Secret,
		authHandler,
		docHandler,
		chatHandler,
		searchHandler,
		kbHandler,
		researchHandler,
	)

	// 12. Create upload directory
	os.MkdirAll(cfg.Storage.UploadDir, 0755)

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

	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	if docReaderClient != nil {
		docReaderClient.Close()
	}

	log.Println("Server exited gracefully")
}
