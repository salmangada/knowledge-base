package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/spf13/viper"
)

type Config struct {
	Server        ServerConfig        `mapstructure:"server"`
	Conversation  ConversationConfig  `mapstructure:"conversation"`
	KnowledgeBase KnowledgeBaseConfig `mapstructure:"knowledge_base"`
	Prompts       PromptsConfig       `mapstructure:"prompts"`
	DB            DBConfig
	Qdrant        QdrantConfig
	Neo4j         Neo4jConfig
	DocReader     DocReaderConfig
	Reranker      RerankerConfig
	LLM           LLMConfig
	Ollama        OllamaConfig
	DeepSeek      DeepSeekConfig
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
	Port int    `mapstructure:"port"`
	Host string `mapstructure:"host"`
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
	KeywordThreshold     float64 `mapstructure:"keyword_threshold"`
}

type KnowledgeBaseConfig struct {
	ChunkSize    int `mapstructure:"chunk_size"`
	ChunkOverlap int `mapstructure:"chunk_overlap"`
}

type PromptsConfig struct {
	System                string `mapstructure:"system"`
	ContextTemplate       string `mapstructure:"context_template"`
	Rewrite               string `mapstructure:"rewrite"`
	Rerank                string `mapstructure:"rerank"`
	EntityExtraction      string `mapstructure:"entity_extraction"`
	ResumeExtraction      string `mapstructure:"resume_extraction"`
	ResumeSystem          string `mapstructure:"resume_system"`
	ResumeContextTemplate string `mapstructure:"resume_context_template"`
	ResearchSystem        string `mapstructure:"research_system"`
	ResearchContext       string `mapstructure:"research_context"`
	DRPlan                string `mapstructure:"dr_plan"`
	DRNotes               string `mapstructure:"dr_notes"`
	DRGap                 string `mapstructure:"dr_gap"`
	DRSection             string `mapstructure:"dr_section"`
	DRAssemble            string `mapstructure:"dr_assemble"`
}

type ResearchConfig struct {
	SearchProvider string
	TavilyAPIKey   string
	SerpAPIKey     string
	BraveAPIKey    string
	SearXNGURL     string
	MaxResults     int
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

type DocReaderConfig struct {
	Addr string
}

type RerankerConfig struct {
	URL string
}

type LLMConfig struct {
	OpenAIKey     string
	OpenAIBaseURL string
	AnthropicKey  string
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
	APIKey    string
	BaseURL   string
	ChatModel string
}

type JWTConfig struct {
	Secret string
	Expiry time.Duration
}

type StorageConfig struct {
	UploadDir     string
	MaxFileSizeMB int
}

type EmbeddingConfig struct {
	Model           string
	Provider        string
	Dimensions      int
	BatchSize       int
	ConcurrencyPool int
	BaseURL         string
	APIKey          string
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

	cfg.DocReader = DocReaderConfig{
		Addr: getEnv("DOCREADER_ADDR", "localhost:50051"),
	}

	cfg.Reranker = RerankerConfig{
		URL: getEnv("RERANKER_URL", ""),
	}

	cfg.LLM = LLMConfig{
		OpenAIKey:     getEnv("OPENAI_API_KEY", ""),
		OpenAIBaseURL: getEnv("OPENAI_BASE_URL", "https://api.openai.com/v1"),
		AnthropicKey:  getEnv("ANTHROPIC_API_KEY", ""),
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
		UploadDir:     getEnv("UPLOAD_DIR", "./uploads"),
		MaxFileSizeMB: getEnvInt("MAX_FILE_SIZE_MB", 50),
	}

	cfg.Embedding = EmbeddingConfig{
		Model:           getEnv("EMBEDDING_MODEL", "text-embedding-3-small"),
		Provider:        getEnv("EMBEDDING_PROVIDER", ""),
		Dimensions:      getEnvInt("EMBEDDING_DIMENSIONS", 1536),
		BatchSize:       getEnvInt("BATCH_EMBED_SIZE", 5),
		ConcurrencyPool: getEnvInt("CONCURRENCY_POOL_SIZE", 5),
		BaseURL:         getEnv("EMBEDDING_BASE_URL", ""),
		APIKey:          getEnv("EMBEDDING_API_KEY", ""),
	}

	cfg.Ollama = OllamaConfig{
		Enable:         getEnv("OLLAMA_ENABLE", "false") == "true",
		BaseURL:        getEnv("OLLAMA_BASE_URL", "http://localhost:11434"),
		EmbeddingModel: getEnv("OLLAMA_EMBEDDING_MODEL", "nomic-embed-text"),
		ChatModel:      getEnv("OLLAMA_CHAT_MODEL", "llama3.2"),
	}

	cfg.DeepSeek = DeepSeekConfig{
		APIKey:    getEnv("DEEPSEEK_API_KEY", ""),
		BaseURL:   getEnv("DEEPSEEK_BASE_URL", "https://api.deepseek.com"),
		ChatModel: getEnv("DEEPSEEK_CHAT_MODEL", "deepseek-chat"),
	}

	cfg.Research = ResearchConfig{
		SearchProvider: getEnv("RESEARCH_SEARCH_PROVIDER", "tavily"),
		TavilyAPIKey:   getEnv("TAVILY_API_KEY", ""),
		SerpAPIKey:     getEnv("SERPAPI_KEY", ""),
		BraveAPIKey:    getEnv("BRAVE_API_KEY", ""),
		SearXNGURL:     getEnv("SEARXNG_URL", ""),
		MaxResults:     getEnvInt("RESEARCH_MAX_RESULTS", 5),
	}

	if cfg.Server.Port == 0 {
		cfg.Server.Port = getEnvInt("APP_PORT", 8080)
	}
	if cfg.Server.Host == "" {
		cfg.Server.Host = "0.0.0.0"
	}

	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}
