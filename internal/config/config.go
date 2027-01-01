package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"
)

type Config struct {
	Server        ServerConfig        `mapstructure:"server"`
	Conversation  ConversationConfig  `mapstructure:"conversation"`
	KnowledgeBase KnowledgeBaseConfig `mapstructure:"knowledge_base"`
	Graph         GraphConfig         `mapstructure:"graph"`
	Prompts       PromptsConfig       `mapstructure:"prompts"`
	Logging       LoggingConfig       `mapstructure:"-"`
	DB            DBConfig
	Qdrant        QdrantConfig
	Neo4j         Neo4jConfig
	DocReader     DocReaderConfig
	Reranker      RerankerConfig
	LLM           LLMConfig
	Ollama        OllamaConfig
	DeepSeek      DeepSeekConfig
	Gemini        GeminiConfig
	JWT           JWTConfig
	Storage       StorageConfig
	Embedding     EmbeddingConfig
	Research      ResearchConfig
	DeepResearch  DeepResearchConfig `mapstructure:"deep_research"`
}

type DeepResearchPreset struct {
	Sections           int `mapstructure:"sections"`
	QueriesPerSection  int `mapstructure:"queries_per_section"`
	WebResultsPerQuery int `mapstructure:"web_results_per_query"`
	KBResultsPerQuery  int `mapstructure:"kb_results_per_query"`
	PagesPerSection    int `mapstructure:"pages_per_section"`
	PassagesPerSection int `mapstructure:"passages_per_section"`
	GapQueries         int `mapstructure:"gap_queries"`
	WordsPerSection    int `mapstructure:"words_per_section"`
}

type DeepResearchConfig struct {
	Presets               map[string]DeepResearchPreset `mapstructure:"presets"`
	MaxConcurrentRuns     int                           `mapstructure:"max_concurrent_runs"`
	RunTimeout            time.Duration                 `mapstructure:"run_timeout"`
	MaxLLMCalls           int                           `mapstructure:"max_llm_calls"`
	MaxWebSearches        int                           `mapstructure:"max_web_searches"`
	MaxKBSearches         int                           `mapstructure:"max_kb_searches"`
	MaxPages              int                           `mapstructure:"max_pages"`
	MaxConcurrentSections int                           `mapstructure:"max_concurrent_sections"`
	MaxConcurrentFetches  int                           `mapstructure:"max_concurrent_fetches"`
	OllamaNumCtx          int                           `mapstructure:"ollama_num_ctx"`
}

// Warnings lists deep research settings that look wrong (missing presets,
// zero counts or limits). Startup logs them; they are not fatal.
func (d DeepResearchConfig) Warnings() []string {
	var out []string
	if len(d.Presets) == 0 {
		out = append(out, "deep_research.presets is empty: every deep research request will be rejected")
	}
	for _, name := range []string{"quick", "standard", "deep"} {
		p, ok := d.Presets[name]
		if !ok {
			if len(d.Presets) > 0 {
				out = append(out, fmt.Sprintf("deep_research.presets.%s is missing", name))
			}
			continue
		}
		for _, f := range []struct {
			key string
			v   int
		}{
			{"sections", p.Sections}, {"queries_per_section", p.QueriesPerSection},
			{"web_results_per_query", p.WebResultsPerQuery}, {"kb_results_per_query", p.KBResultsPerQuery},
			{"passages_per_section", p.PassagesPerSection}, {"words_per_section", p.WordsPerSection},
		} {
			if f.v <= 0 {
				out = append(out, fmt.Sprintf("deep_research.presets.%s.%s is %d", name, f.key, f.v))
			}
		}
	}
	for _, f := range []struct {
		key string
		v   int
	}{
		{"max_concurrent_runs", d.MaxConcurrentRuns}, {"max_llm_calls", d.MaxLLMCalls},
		{"max_web_searches", d.MaxWebSearches}, {"max_kb_searches", d.MaxKBSearches},
		{"max_pages", d.MaxPages}, {"max_concurrent_sections", d.MaxConcurrentSections},
		{"max_concurrent_fetches", d.MaxConcurrentFetches},
	} {
		if f.v <= 0 {
			out = append(out, fmt.Sprintf("deep_research.%s is %d", f.key, f.v))
		}
	}
	if d.RunTimeout <= 0 {
		out = append(out, "deep_research.run_timeout is not set (the 15m default is used)")
	}
	return out
}

type ServerConfig struct {
	Port        int      `mapstructure:"port"`
	Host        string   `mapstructure:"host"`
	CORSOrigins []string `mapstructure:"-"`
}

type ConversationConfig struct {
	MaxRounds            int     `mapstructure:"max_rounds"`
	EmbeddingTopK        int     `mapstructure:"embedding_top_k"`
	VectorThreshold      float64 `mapstructure:"vector_threshold"`
	RerankThreshold      float64 `mapstructure:"rerank_threshold"`
	RerankTopK           int     `mapstructure:"rerank_top_k"`
	EnableRewrite        bool    `mapstructure:"enable_rewrite"`
	EnableRerank         bool    `mapstructure:"enable_rerank"`
	EnableQueryExpansion bool    `mapstructure:"enable_query_expansion"`
	// EnablePlanner lets a model call decide, per question, between a lookup,
	// a summary, a comparison or a clarifying question (planner.go). It
	// replaces the rewrite call for follow-ups. Off: lookups only, as before.
	EnablePlanner bool `mapstructure:"enable_planner"`
	// EnableSecondSearch lets the model search again for a fact the first
	// search lacks: by tool (chat_tool_search.go) or, without tool support, by
	// a check line (chat_second_search.go).
	EnableSecondSearch bool `mapstructure:"enable_second_search"`
	// AnswerTemperature is the sampling temperature of the chat answer. Low
	// keeps answers close to the sources' wording and numbers.
	AnswerTemperature float64 `mapstructure:"answer_temperature"`
	// ContextBudgetChars caps the passages a lookup sends to the answer
	// model, after top-K; 0 means no cap.
	ContextBudgetChars int `mapstructure:"context_budget_chars"`
	// HistoryBudgetChars caps the earlier conversation sent with a question.
	// The last round is always whole; 0 means no cap.
	HistoryBudgetChars int     `mapstructure:"history_budget_chars"`
	KeywordThreshold   float64 `mapstructure:"keyword_threshold"`
}

type KnowledgeBaseConfig struct {
	ChunkSize    int `mapstructure:"chunk_size"`
	ChunkOverlap int `mapstructure:"chunk_overlap"`
	// SummarizeDocuments writes a summary of each document, and of its
	// sections, at ingest: at most 25 model calls per document. Chat uses
	// them for summaries, comparisons and choosing documents.
	SummarizeDocuments bool `mapstructure:"summarize_documents"`
	// QuestionConcurrency is how many question calls run at once per document (default 8).
	QuestionConcurrency int `mapstructure:"question_concurrency"`
	// QuestionConfirmChunks pauses a document before questions when more chunks need them (0 = off).
	QuestionConfirmChunks int `mapstructure:"question_confirm_chunks"`
}

type GraphConfig struct {
	// ConfirmCalls pauses a file that needs more model calls than this (0 = off).
	ConfirmCalls int `mapstructure:"confirm_calls"`
}

type PromptsConfig struct {
	System          string `mapstructure:"system"`
	ContextTemplate string `mapstructure:"context_template"`
	Rewrite         string `mapstructure:"rewrite"`
	// Planner overrides the built-in planner prompt (defaultPlannerPrompt).
	Planner         string `mapstructure:"planner"`
	Rerank          string `mapstructure:"rerank"`
	ResearchSystem  string `mapstructure:"research_system"`
	ResearchContext string `mapstructure:"research_context"`
	DRPlan          string `mapstructure:"dr_plan"`
	DRNotes         string `mapstructure:"dr_notes"`
	DRGap           string `mapstructure:"dr_gap"`
	DRSection       string `mapstructure:"dr_section"`
	DRAssemble      string `mapstructure:"dr_assemble"`
}

type ResearchConfig struct {
	SearXNGURL string
	MaxResults int
}

type DBConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Name     string
}

type QdrantConfig struct {
	Host       string
	Port       int
	Collection string
}

type Neo4jConfig struct {
	Enable   bool
	URI      string
	Username string
	Password string
}

// LoggingConfig controls diagnostic logging.
type LoggingConfig struct {
	// LLM is "off", "summary" (one line per model call and reply) or "full"
	// (also every prompt message and the reply text).
	LLM string
	// LLMMaxChars clips each logged prompt message and reply; 0 logs them whole.
	LLMMaxChars int
}

type DocReaderConfig struct {
	Addr string
	// ParseTimeoutMinutes caps one document parse. Large PDFs (hundreds of
	// pages, scanned pages that need OCR) can take many minutes on CPU.
	ParseTimeoutMinutes int
	// IngestWorkers is how many documents are processed at once.
	IngestWorkers int
	// IngestMaxPerUser caps how many of one user's documents are processed
	// at once, so one large upload cannot hold every worker; 0 means no cap.
	IngestMaxPerUser int
}

type RerankerConfig struct {
	URL string
}

type LLMConfig struct {
	OpenAIBaseURL string
	ChatModel     string
	OllamaBaseURL string
	OllamaModel   string
}

type OllamaConfig struct {
	Enable         bool
	BaseURL        string
	EmbeddingModel string
	ChatModel      string
}

type DeepSeekConfig struct {
	BaseURL   string
	ChatModel string
}

// GeminiConfig points at the Gemini Developer API (keys are per user).
type GeminiConfig struct {
	BaseURL        string
	ChatModel      string
	EmbeddingModel string // used when EMBEDDING_PROVIDER=gemini
}

type JWTConfig struct {
	Secret string
	Expiry time.Duration
}

type StorageConfig struct {
	UploadDir     string
	MaxFileSizeMB int
	// MaxDocsPerKB caps the documents in one knowledge base; 0 means no limit.
	MaxDocsPerKB int
	// MaxDocsPerSection is the same for a section of Graph.
	MaxDocsPerSection int
	// MaxStorageMBPerUser caps the total size of a user's files; 0 means no limit.
	MaxStorageMBPerUser int
	// Backend is "local" (files in UploadDir) or "minio" (any S3-compatible store).
	Backend string
	S3      S3StorageConfig
}

type S3StorageConfig struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
	UseSSL    bool
	Region    string
}

type EmbeddingConfig struct {
	Model           string
	Provider        string
	Dimensions      int
	BatchSize       int
	ConcurrencyPool int
	BaseURL         string
	// RequiresKey is honoured only for the openai-compatible provider.
	RequiresKey bool
}

func Load() (*Config, error) {
	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath("./config")
	viper.AddConfigPath(".")

	if err := viper.ReadInConfig(); err != nil {
		return nil, err
	}

	cfg := &Config{}
	if err := viper.Unmarshal(cfg); err != nil {
		return nil, err
	}

	cfg.DB = DBConfig{
		Host:     getEnv("DB_HOST", "localhost"),
		Port:     getEnvInt("DB_PORT", 5432),
		User:     getEnv("DB_USER", "postgres"),
		Password: getEnv("DB_PASSWORD", "postgres123"),
		Name:     getEnv("DB_NAME", "knowledge_base"),
	}

	cfg.Qdrant = QdrantConfig{
		Host:       getEnv("QDRANT_HOST", "localhost"),
		Port:       getEnvInt("QDRANT_PORT", 6334),
		Collection: getEnv("QDRANT_COLLECTION", "kb_embeddings"),
	}

	cfg.Neo4j = Neo4jConfig{
		Enable:   getEnv("NEO4J_ENABLE", "false") == "true",
		URI:      getEnv("NEO4J_URI", "bolt://localhost:7687"),
		Username: getEnv("NEO4J_USERNAME", "neo4j"),
		Password: getEnv("NEO4J_PASSWORD", "password"),
	}

	cfg.Logging = LoggingConfig{
		LLM:         strings.ToLower(strings.TrimSpace(getEnv("LLM_LOG", "full"))),
		LLMMaxChars: getEnvInt("LLM_LOG_MAX_CHARS", 0),
	}

	cfg.DocReader = DocReaderConfig{
		Addr:                getEnv("DOCREADER_ADDR", "localhost:50051"),
		ParseTimeoutMinutes: getEnvInt("DOCREADER_TIMEOUT_MINUTES", 30),
		IngestWorkers:       getEnvInt("INGEST_WORKERS", 2),
		IngestMaxPerUser:    getEnvInt("INGEST_MAX_PER_USER", 2),
	}

	cfg.Reranker = RerankerConfig{
		URL: getEnv("RERANKER_URL", ""),
	}

	cfg.LLM = LLMConfig{
		OpenAIBaseURL: getEnv("OPENAI_BASE_URL", "https://api.openai.com/v1"),
		ChatModel:     getEnv("CHAT_MODEL", "gpt-4o-mini"),
	}

	expiry, err := time.ParseDuration(getEnv("JWT_EXPIRY", "24h"))
	if err != nil {
		expiry = 24 * time.Hour
	}
	cfg.JWT = JWTConfig{
		Secret: getEnv("JWT_SECRET", "change-me-in-production"),
		Expiry: expiry,
	}

	cfg.Storage = StorageConfig{
		UploadDir:           getEnv("UPLOAD_DIR", "./uploads"),
		MaxFileSizeMB:       getEnvInt("MAX_FILE_SIZE_MB", 50),
		MaxDocsPerKB:        getEnvInt("MAX_DOCS_PER_KB", 100),
		MaxDocsPerSection:   getEnvInt("MAX_DOCS_PER_SECTION", 1000),
		MaxStorageMBPerUser: getEnvInt("MAX_STORAGE_MB_PER_USER", 2048),
		Backend:             strings.ToLower(strings.TrimSpace(getEnv("STORAGE_BACKEND", "local"))),
		S3: S3StorageConfig{
			Endpoint:  getEnv("MINIO_ENDPOINT", ""),
			AccessKey: getEnv("MINIO_ACCESS_KEY", ""),
			SecretKey: getEnv("MINIO_SECRET_KEY", ""),
			Bucket:    getEnv("MINIO_BUCKET", "documents"),
			UseSSL:    envBool("MINIO_USE_SSL", false),
			Region:    getEnv("MINIO_REGION", ""),
		},
	}

	cfg.Embedding = EmbeddingConfig{
		Model:           getEnv("EMBEDDING_MODEL", "text-embedding-3-small"),
		Provider:        getEnv("EMBEDDING_PROVIDER", ""),
		Dimensions:      getEnvInt("EMBEDDING_DIMENSIONS", 1536),
		BatchSize:       getEnvInt("BATCH_EMBED_SIZE", 100),
		ConcurrencyPool: getEnvInt("CONCURRENCY_POOL_SIZE", 5),
		BaseURL:         getEnv("EMBEDDING_BASE_URL", ""),
		RequiresKey:     envBool("EMBEDDING_REQUIRES_KEY", true),
	}

	cfg.Ollama = OllamaConfig{
		Enable:         getEnv("OLLAMA_ENABLE", "false") == "true",
		BaseURL:        getEnv("OLLAMA_BASE_URL", "http://localhost:11434"),
		EmbeddingModel: getEnv("OLLAMA_EMBEDDING_MODEL", "nomic-embed-text"),
		ChatModel:      getEnv("OLLAMA_CHAT_MODEL", "llama3.2"),
	}

	cfg.DeepSeek = DeepSeekConfig{
		BaseURL:   getEnv("DEEPSEEK_BASE_URL", "https://api.deepseek.com"),
		ChatModel: getEnv("DEEPSEEK_CHAT_MODEL", "deepseek-chat"),
	}

	cfg.Gemini = GeminiConfig{
		BaseURL:        getEnv("GEMINI_BASE_URL", "https://generativelanguage.googleapis.com/v1beta"),
		ChatModel:      getEnv("GEMINI_CHAT_MODEL", "gemini-3.5-flash-lite"),
		EmbeddingModel: getEnv("GEMINI_EMBEDDING_MODEL", "gemini-embedding-2"),
	}

	cfg.Research = ResearchConfig{
		SearXNGURL: getEnv("SEARXNG_URL", ""),
		MaxResults: getEnvInt("RESEARCH_MAX_RESULTS", 5),
	}

	if cfg.Server.Port == 0 {
		cfg.Server.Port = getEnvInt("APP_PORT", 8080)
	}
	if cfg.Server.Host == "" {
		cfg.Server.Host = "0.0.0.0"
	}
	cfg.Server.CORSOrigins = splitList(getEnv("CORS_ALLOWED_ORIGINS", ""))

	return cfg, nil
}

// splitList splits a comma-separated value, dropping blanks.
func splitList(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// envBool parses a boolean env var case-insensitively; empty or invalid
// values yield the fallback.
func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

// DeprecatedKeyVars are environment variables that used to carry server-wide
// API keys. They are no longer read: keys are saved per user in Settings.
var DeprecatedKeyVars = []string{
	"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "DEEPSEEK_API_KEY", "EMBEDDING_API_KEY",
	"TAVILY_API_KEY", "SERPAPI_KEY", "BRAVE_API_KEY", "RESEARCH_SEARCH_PROVIDER",
}

// DeprecatedKeyWarnings returns one warning per deprecated variable that is
// set. It never includes the values.
func DeprecatedKeyWarnings(getenv func(string) string) []string {
	var out []string
	for _, name := range DeprecatedKeyVars {
		if getenv(name) != "" {
			out = append(out, name+" is ignored: keys are now saved per user in Settings")
		}
	}
	return out
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}

// EmbeddingWarnings returns startup warnings about the embedding setup: with
// Ollama enabled, "auto" (or empty) no longer picks Ollama for embeddings.
func (c *Config) EmbeddingWarnings() []string {
	p := strings.ToLower(strings.TrimSpace(c.Embedding.Provider))
	if (p == "" || p == "auto") && c.Ollama.Enable {
		return []string{"EMBEDDING_PROVIDER=auto now means openai; set EMBEDDING_PROVIDER=ollama if you embed with Ollama"}
	}
	return nil
}

// ResolvedEmbedding is the deployment's embedding setup after applying the
// provider rules. It never carries a key: keys are per user.
type ResolvedEmbedding struct {
	Provider  string
	Model     string
	BaseURL   string
	Dimension int
	NeedsKey  bool
}

// ResolveEmbedding maps EMBEDDING_PROVIDER to a concrete setup. "auto" and an
// empty value mean openai, so deployments keep their existing vector model.
func (c *Config) ResolveEmbedding() ResolvedEmbedding {
	r := ResolvedEmbedding{
		Model:     c.Embedding.Model,
		Dimension: c.Embedding.Dimensions,
		NeedsKey:  true,
	}
	switch strings.ToLower(strings.TrimSpace(c.Embedding.Provider)) {
	case "ollama":
		r.Provider = "ollama"
		r.Model = c.Ollama.EmbeddingModel
		r.BaseURL = c.Ollama.BaseURL
		r.NeedsKey = false
	case "deepseek":
		r.Provider = "deepseek"
		r.BaseURL = "https://api.deepseek.com/v1"
	case "gemini":
		// EMBEDDING_DIMENSIONS is sent as outputDimensionality (128-3072).
		r.Provider = "gemini"
		r.Model = c.Gemini.EmbeddingModel
		r.BaseURL = c.Gemini.BaseURL
	case "openai-compatible":
		r.Provider = "openai-compatible"
		r.BaseURL = c.Embedding.BaseURL
		r.NeedsKey = c.Embedding.RequiresKey
	default:
		r.Provider = "openai"
		r.BaseURL = c.LLM.OpenAIBaseURL
	}
	return r
}
