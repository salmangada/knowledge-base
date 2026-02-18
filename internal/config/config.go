package config

import (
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
	Redis         RedisConfig
	Qdrant        QdrantConfig
	Neo4j         Neo4jConfig
	DocReader     DocReaderConfig
	LLM           LLMConfig
	Ollama        OllamaConfig
	JWT           JWTConfig
	Storage       StorageConfig
	Embedding     EmbeddingConfig
	Research      ResearchConfig
}

type ServerConfig struct {
	Port int    `mapstructure:"port"`
	Host string `mapstructure:"host"`
}

type ConversationConfig struct {
	MaxRounds       int     `mapstructure:"max_rounds"`
	EmbeddingTopK   int     `mapstructure:"embedding_top_k"`
	VectorThreshold float64 `mapstructure:"vector_threshold"`
	RerankThreshold float64 `mapstructure:"rerank_threshold"`
	RerankTopK      int     `mapstructure:"rerank_top_k"`
	EnableRewrite   bool    `mapstructure:"enable_rewrite"`
	EnableRerank    bool    `mapstructure:"enable_rerank"`
}

type KnowledgeBaseConfig struct {
	ChunkSize    int `mapstructure:"chunk_size"`
	ChunkOverlap int `mapstructure:"chunk_overlap"`
}

type PromptsConfig struct {
	System           string `mapstructure:"system"`
	ContextTemplate  string `mapstructure:"context_template"`
	Rewrite          string `mapstructure:"rewrite"`
	Rerank           string `mapstructure:"rerank"`
	EntityExtraction string `mapstructure:"entity_extraction"`
	ResearchSystem   string `mapstructure:"research_system"`
	ResearchContext  string `mapstructure:"research_context"`
}

type ResearchConfig struct {
	SearchProvider string
	TavilyAPIKey   string
	SerpAPIKey     string
	MaxResults     int
}

type DBConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Name     string
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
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

type JWTConfig struct {
	Secret string
	Expiry time.Duration
}

type StorageConfig struct {
	UploadDir     string
	MaxFileSizeMB int
}

type EmbeddingConfig struct {
	Model             string
	Dimensions        int
	BatchSize         int
	ConcurrencyPool   int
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

	cfg.Redis = RedisConfig{
		Addr:     getEnv("REDIS_ADDR", "localhost:6379"),
		Password: getEnv("REDIS_PASSWORD", ""),
		DB:       getEnvInt("REDIS_DB", 0),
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
		Dimensions:      getEnvInt("EMBEDDING_DIMENSIONS", 1536),
		BatchSize:       getEnvInt("BATCH_EMBED_SIZE", 5),
		ConcurrencyPool: getEnvInt("CONCURRENCY_POOL_SIZE", 5),
	}

	cfg.Ollama = OllamaConfig{
		Enable:         getEnv("OLLAMA_ENABLE", "false") == "true",
		BaseURL:        getEnv("OLLAMA_BASE_URL", "http://localhost:11434"),
		EmbeddingModel: getEnv("OLLAMA_EMBEDDING_MODEL", "nomic-embed-text"),
		ChatModel:      getEnv("OLLAMA_CHAT_MODEL", "llama3.2"),
	}

	cfg.Research = ResearchConfig{
		SearchProvider: getEnv("RESEARCH_SEARCH_PROVIDER", "tavily"),
		TavilyAPIKey:   getEnv("TAVILY_API_KEY", ""),
		SerpAPIKey:     getEnv("SERPAPI_KEY", ""),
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
