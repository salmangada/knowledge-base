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
	"github.com/salman/knowledge-base/internal/graph"
	"github.com/salman/knowledge-base/internal/graphdb"
	"github.com/salman/knowledge-base/internal/handler"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/router"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/deepresearch"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch/fetch"
	"github.com/salman/knowledge-base/internal/storage"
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
	llm.SetLogging(llm.LogMode(cfg.Logging.LLM), cfg.Logging.LLMMaxChars)
	log.Printf("Model call logging: %s (LLM_LOG)", cfg.Logging.LLM)
	docReaderClient := service.NewDocReaderClient(cfg.DocReader.Addr, time.Duration(cfg.DocReader.ParseTimeoutMinutes)*time.Minute)

	qdrantStore, err := vectorstore.NewQdrantStore(cfg.Qdrant.Host, cfg.Qdrant.Port, cfg.Qdrant.Collection)
	if err != nil {
		log.Fatalf("Failed to connect to Qdrant: %v", err)
	}
	defer qdrantStore.Close()

	// 5. Initialize LLM clients
	// The server holds only its own Ollama; every paid key is per user.
	llmClients := make(map[llm.Provider]llm.Client)

	if cfg.Ollama.Enable {
		ollamaClient := llm.NewOllamaClient(cfg.Ollama.BaseURL, cfg.Ollama.ChatModel)
		llmClients[llm.ProviderOllama] = ollamaClient
		log.Printf("Ollama client initialized (model: %s)", cfg.Ollama.ChatModel)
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
	userSettingsRepo := repository.NewUserSettingsRepository(db)
	evalJobRepo := repository.NewEvalJobRepository(db)
	if n, err := evalJobRepo.FailInterrupted(context.Background(), "Interrupted by a server restart; run it again."); err != nil {
		log.Printf("Failed to close interrupted eval jobs: %v", err)
	} else if n > 0 {
		log.Printf("Marked %d interrupted eval job(s) failed", n)
	}
	researchReportRepo := repository.NewResearchReportRepository(db)

	// 8. Initialize services
	searchSvc := service.NewSearchService(embeddingSvc, qdrantStore, chunkRepo, cfg)
	crossEncoder := service.NewCrossEncoderClient(cfg.Reranker.URL)
	if crossEncoder != nil {
		log.Printf("Cross-encoder reranker enabled: %s", cfg.Reranker.URL)
	} else {
		log.Println("Cross-encoder reranker disabled (RERANKER_URL is empty)")
	}
	rerankSvc := service.NewRerankService(llmClients, crossEncoder, cfg)
	chatSvc := service.NewChatService(searchSvc, rerankSvc, llmClients, messageRepo, sessionRepo, chunkRepo, docRepo, kbRepo, cfg)
	settingsSvc := service.NewSettingsService(userSettingsRepo, cfg, embeddingSvc.Info())
	settingsSvc.SetEmbedder(embeddingSvc)
	docSvc := service.NewDocumentService(docRepo, chunkRepo, kbRepo, docReaderClient, embeddingSvc, qdrantStore, llmClients, settingsSvc, cfg)
	summaryRepo := repository.NewSummaryRepository(db)
	docSvc.SetSummaries(summaryRepo)
	chatSvc.SetSummaries(summaryRepo)
	docSvc.SetStorage(mustDocumentStorage(cfg))
	graphStore := graph.NewStore(db)
	graphSync, stopGraphSync := startGraphSync(cfg, graphStore)
	defer stopGraphSync()
	graphBuilder := graph.NewBuilder(graphStore, graphSync, cfg.Graph.ConfirmCalls)
	docSvc.SetGraph(graphBuilder)
	if n, err := docSvc.RecoverOnStartup(context.Background()); err != nil {
		log.Printf("Warning: could not count queued documents: %v", err)
	} else if n > 0 {
		log.Printf("Resuming %d queued document(s) from an earlier run", n)
	}
	// Remove what deleted knowledge bases left behind (older deletes kept
	// their documents; a delete can also stop halfway).
	go func() {
		n, err := docSvc.PurgeDeletedKnowledgeBases(context.Background())
		if err != nil {
			log.Printf("Warning: cleaning up deleted knowledge bases: %v", err)
		}
		if n > 0 {
			log.Printf("Removed %d document(s) left in deleted knowledge bases", n)
		}
		if n, err := graphBuilder.Sweep(context.Background()); err != nil {
			log.Printf("Warning: cleaning up deleted files in Graph: %v", err)
		} else if n > 0 {
			log.Printf("Removed %d deleted file(s) from Graph", n)
		}
	}()
	stopIngest := docSvc.StartIngest(service.IngestOptions{
		Workers:    cfg.DocReader.IngestWorkers,
		MaxPerUser: cfg.DocReader.IngestMaxPerUser,
	})

	// 9. Initialize handlers
	authHandler := handler.NewAuthHandler(userRepo, handler.AuthConfig{
		JWTSecret: cfg.JWT.Secret,
		JWTExpiry: cfg.JWT.Expiry.String(),
	})
	docHandler := handler.NewDocumentHandler(docSvc)
	chatHandler := handler.NewChatHandler(chatSvc, settingsSvc)
	searchHandler := handler.NewSearchHandler(searchSvc, kbRepo, settingsSvc)
	kbHandler := handler.NewKnowledgeBaseHandler(kbRepo, docSvc)
	settingsHandler := handler.NewSettingsHandler(settingsSvc)
	evalHandler := handler.NewEvalHandler(searchSvc, kbRepo, rerankSvc, evalJobRepo, settingsSvc, chatSvc)

	// 10. Initialize research feature (routes are always on; web search is optional)
	researchSvc := service.NewResearchService(llmClients, cfg)
	researchHandler := handler.NewResearchHandler(researchSvc, settingsSvc)

	for _, w := range append(config.DeprecatedKeyWarnings(os.Getenv), cfg.EmbeddingWarnings()...) {
		log.Printf("Warning: %s", w)
	}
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
	drService := deepresearch.NewService(researchReportRepo, drRunner, settingsSvc, kbRepo, cfg.DeepResearch)
	deepResearchHandler := handler.NewDeepResearchHandler(drService, settingsSvc)

	// 11. Setup router
	r := router.NewRouter(
		cfg.JWT.Secret,
		router.Options{
			CORSOrigins:    cfg.Server.CORSOrigins,
			MaxBodyBytes:   10 << 20,
			MaxUploadBytes: int64(cfg.Storage.MaxFileSizeMB+1) << 20,
		},
		authHandler,
		docHandler,
		chatHandler,
		searchHandler,
		kbHandler,
		researchHandler,
		settingsHandler,
		evalHandler,
		deepResearchHandler,
		handler.NewFeedbackHandler(repository.NewFeedbackRepository(db)),
		handler.NewGraphHandler(graphStore, docSvc, graphSync, graph.NewSearcher(graphStore, graphSync, searchSvc), settingsSvc),
	)

	// 12. Create upload directory (also used to read files saved before a switch to MinIO)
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

	// Stop ingest workers: the documents they hold go back to pending and
	// resume on the next start.
	stopIngest()

	if docReaderClient != nil {
		docReaderClient.Close()
	}

	log.Println("Server exited gracefully")
}

// startGraphSync keeps Neo4j up to date in the background. It returns nil
// when Neo4j is turned off: Graph then works without following connections.
func startGraphSync(cfg *config.Config, store *graph.Store) (*graph.Syncer, func()) {
	if !cfg.Neo4j.Enable {
		log.Println("Graph database: off (set NEO4J_ENABLE=true to use Neo4j)")
		return nil, func() {}
	}
	if cfg.Neo4j.Password == "password" || cfg.Neo4j.Password == "neo4j" {
		log.Println("Warning: Neo4j uses the default password; set NEO4J_PASSWORD")
	}
	neo4jClient, err := graphdb.New(cfg.Neo4j.URI, cfg.Neo4j.Username, cfg.Neo4j.Password)
	if err != nil {
		log.Printf("Warning: Graph database: %v", err)
		return nil, func() {}
	}
	sync := graph.NewSyncer(store, graph.NewNeo4jIndex(neo4jClient))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		sync.Run(ctx)
	}()
	return sync, func() {
		cancel()
		<-done
		_ = neo4jClient.Close(context.Background())
	}
}

func buildEmbeddingConfig(cfg *config.Config, pool *ants.Pool) service.EmbeddingConfig {
	r := cfg.ResolveEmbedding()
	embeddingCfg := service.EmbeddingConfig{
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
		embeddingCfg.Provider = service.EmbeddingProviderOllama
		embeddingCfg.OllamaBaseURL = r.BaseURL
		embeddingCfg.BaseURL = ""

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		dimension, err := service.DetectOllamaEmbeddingDimension(ctx, r.BaseURL, r.Model)
		cancel()
		if err == nil && dimension > 0 {
			embeddingCfg.Dimension = dimension
		} else {
			fallback := r.Dimension
			if fallback == 1536 {
				fallback = 768
			}
			embeddingCfg.Dimension = fallback
			log.Printf("Warning: could not detect Ollama embedding dimension (%v); using %d", err, fallback)
		}
	case "deepseek", "openai-compatible":
		embeddingCfg.Provider = service.EmbeddingProviderOpenAICompatible
	case "gemini":
		embeddingCfg.Provider = service.EmbeddingProviderGemini
	default:
		embeddingCfg.Provider = service.EmbeddingProviderOpenAI
	}

	log.Printf("Embeddings: provider=%s model=%s dimension=%d", r.Provider, embeddingCfg.Model, embeddingCfg.Dimension)
	return embeddingCfg
}

// mustDocumentStorage builds where uploads are kept. With STORAGE_BACKEND=minio
// the server stops at startup if the bucket can't be reached, rather than
// accepting uploads it can't save. Files saved on disk earlier stay readable.
func mustDocumentStorage(cfg *config.Config) storage.Store {
	local := storage.Local{Dir: cfg.Storage.UploadDir}
	switch cfg.Storage.Backend {
	case "", "local":
		log.Printf("Document storage: local disk (%s)", cfg.Storage.UploadDir)
		return storage.Router{Default: local, Local: local}
	case "minio", "s3":
		s3cfg := cfg.Storage.S3
		objects, err := storage.NewS3(storage.S3Config{
			Endpoint: s3cfg.Endpoint, AccessKey: s3cfg.AccessKey, SecretKey: s3cfg.SecretKey,
			Bucket: s3cfg.Bucket, UseSSL: s3cfg.UseSSL, Region: s3cfg.Region,
		})
		if err != nil {
			log.Fatalf("Document storage: %v (set MINIO_ENDPOINT and MINIO_BUCKET)", err)
		}
		// MinIO may still be starting (compose starts both together): retry ~30s.
		var lastErr error
		for attempt := 0; attempt < 10; attempt++ {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			lastErr = objects.EnsureBucket(ctx)
			cancel()
			if lastErr == nil {
				break
			}
			time.Sleep(3 * time.Second)
		}
		if lastErr != nil {
			log.Fatalf("Document storage: MinIO at %s is not usable: %v", s3cfg.Endpoint, lastErr)
		}
		log.Printf("Document storage: MinIO %s, bucket %q", s3cfg.Endpoint, s3cfg.Bucket)
		return storage.Router{Default: objects, Local: local, Objects: objects}
	default:
		log.Fatalf("Document storage: unknown STORAGE_BACKEND %q (use local or minio)", cfg.Storage.Backend)
		return nil
	}
}
