# AI Knowledge Base

RAG (Retrieval-Augmented Generation) knowledge base system built with Go. Upload documents (PDF, DOCX, XLSX, images), automatically extract and embed content, and interact with your knowledge through an AI-powered chatbot.

- this project is for learning purpose only

## Features

- **Multi-format Document Support**: PDF, DOCX, XLSX, TXT, Markdown, CSV, and images (with OCR)
- **Hybrid Search**: Combines vector similarity search (Qdrant) with knowledge graph traversal (Neo4j)
- **Multiple LLM Providers**: OpenAI GPT and Anthropic Claude support with automatic fallback
- **LLM-based Re-ranking**: Improves search relevance using AI scoring
- **Real-time Streaming**: SSE-based streaming for chat responses
- **Modern Frontend**: Vue 3 + TypeScript + TailwindCSS

## Architecture

```
┌─────────────────────────────────────────────────────────────────────────────┐
│                                  Frontend                                    │
│                        Vue 3 + TypeScript + TailwindCSS                     │
│                    (Document Upload, Chat, Search Views)                     │
└─────────────────────────────────────────────────────────────────────────────┘
                                      │
                                      ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│                              Go API Server                                   │
│                                 (Gin)                                        │
├─────────────────────────────────────────────────────────────────────────────┤
│  Handlers          │  Services              │  Repositories                 │
│  ├── Auth          │  ├── Document          │  ├── User                     │
│  ├── Document      │  ├── Search            │  ├── KnowledgeBase            │
│  ├── Chat          │  ├── Chat              │  ├── Document                 │
│  ├── Search        │  ├── Rerank            │  ├── Chunk                    │
│  └── KnowledgeBase │  ├── Embedding         │  ├── Session                  │
│                    │  └── LLM               │  └── Message                  │
├─────────────────────────────────────────────────────────────────────────────┤
│                            Middleware                                        │
│                    (JWT Auth, CORS, Request Logging)                        │
└─────────────────────────────────────────────────────────────────────────────┘
           │                    │                    │                    │
           ▼                    ▼                    ▼                    ▼
┌──────────────┐    ┌──────────────┐    ┌──────────────┐    ┌──────────────┐
│  PostgreSQL  │    │    Qdrant    │    │    Neo4j     │    │    Redis     │
│  (Metadata)  │    │  (Vectors)   │    │   (Graph)    │    │   (Cache)    │
└──────────────┘    └──────────────┘    └──────────────┘    └──────────────┘
                                      │
                                      ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│                         Python DocReader Service                             │
│                              (gRPC Server)                                   │
├─────────────────────────────────────────────────────────────────────────────┤
│  Parsers                                                                     │
│  ├── PDF Parser (pdfplumber + PaddleOCR fallback)                           │
│  ├── DOCX Parser (python-docx)                                              │
│  ├── Excel Parser (openpyxl)                                                │
│  ├── Image Parser (PaddleOCR)                                               │
│  └── Text Parser (encoding detection)                                       │
├─────────────────────────────────────────────────────────────────────────────┤
│  Text Splitter (recursive chunking with overlap)                            │
└─────────────────────────────────────────────────────────────────────────────┘
                                      │
                                      ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│                            LLM Providers                                     │
│           (OpenAI API / Anthropic Claude API / Ollama Local)                │
└─────────────────────────────────────────────────────────────────────────────┘
```

## RAG Pipeline

```
User Query
    │
    ▼
┌─────────────────┐
│  Load History   │  ← Fetch recent messages from session
└─────────────────┘
    │
    ▼
┌─────────────────┐
│ Rewrite Query   │  ← LLM rewrites query with conversation context
└─────────────────┘
    │
    ▼
┌─────────────────┐
│  Hybrid Search  │  ← Parallel: Qdrant vectors + Neo4j graph
└─────────────────┘
    │
    ▼
┌─────────────────┐
│    Re-rank      │  ← LLM scores passage relevance
└─────────────────┘
    │
    ▼
┌─────────────────┐
│  Filter Top-K   │  ← Select best passages
└─────────────────┘
    │
    ▼
┌─────────────────┐
│ Format Context  │  ← Build prompt with sources
└─────────────────┘
    │
    ▼
┌─────────────────┐
│ Stream Generate │  ← SSE stream LLM response
└─────────────────┘
    │
    ▼
┌─────────────────┐
│ Save Messages   │  ← Persist to database
└─────────────────┘
```

## Tech Stack

| Component | Technology |
|-----------|------------|
| Backend | Go 1.24, Gin, sqlx |
| Frontend | Vue 3, TypeScript, TailwindCSS, Pinia |
| Database | PostgreSQL 16 |
| Vector Store | Qdrant |
| Graph Database | Neo4j (optional) |
| Cache | Redis |
| Document Parser | Python, gRPC, PaddleOCR |
| LLM | OpenAI GPT-4o, Anthropic Claude, Ollama (local) |
| Embeddings | OpenAI text-embedding-3-small, Ollama nomic-embed-text |

## Directory Structure

```
knowledge-base/
├── cmd/
│   └── server/
│       └── main.go              # Application entry point
├── config/
│   └── config.yaml              # Default configuration
├── docker/
│   ├── Dockerfile.app           # Go backend Dockerfile
│   ├── Dockerfile.docreader     # Python service Dockerfile
│   └── Dockerfile.frontend      # Vue frontend Dockerfile
├── docreader/                   # Python document parser service
│   ├── parsers/
│   │   ├── base.py
│   │   ├── pdf_parser.py
│   │   ├── docx_parser.py
│   │   ├── excel_parser.py
│   │   ├── image_parser.py
│   │   └── text_parser.py
│   ├── proto/
│   │   └── docreader.proto
│   ├── server.py
│   ├── splitter.py
│   ├── Dockerfile
│   └── requirements.txt
├── frontend/                    # Vue 3 frontend
│   ├── src/
│   │   ├── api/                 # API client layer
│   │   ├── components/          # Reusable components
│   │   ├── stores/              # Pinia stores
│   │   ├── views/               # Page components
│   │   ├── router/
│   │   └── types/
│   ├── package.json
│   └── vite.config.ts
├── internal/
│   ├── config/
│   │   └── config.go            # Viper-based configuration
│   ├── database/
│   │   └── postgres.go          # Database initialization
│   ├── event/
│   │   ├── eventbus.go          # Per-request pub/sub
│   │   └── sse.go               # SSE streaming adapter
│   ├── handler/                 # HTTP handlers
│   │   ├── auth.go
│   │   ├── chat.go
│   │   ├── document.go
│   │   ├── knowledgebase.go
│   │   └── search.go
│   ├── middleware/
│   │   ├── auth.go              # JWT authentication
│   │   └── cors.go
│   ├── models/                  # Domain models
│   │   ├── user.go
│   │   ├── knowledgebase.go
│   │   ├── document.go
│   │   ├── chunk.go
│   │   ├── session.go
│   │   └── message.go
│   ├── repository/              # Data access layer
│   │   ├── queries.go           # Centralized SQL queries
│   │   ├── user.go
│   │   ├── knowledgebase.go
│   │   ├── document.go
│   │   ├── chunk.go
│   │   ├── session.go
│   │   └── message.go
│   ├── router/
│   │   └── router.go            # Route definitions
│   ├── service/                 # Business logic
│   │   ├── chat.go              # RAG pipeline
│   │   ├── document.go          # Upload & processing
│   │   ├── embedding.go         # Batch embeddings
│   │   ├── llm.go               # LLM abstraction
│   │   ├── ocr.go               # DocReader gRPC client
│   │   ├── rerank.go            # LLM-based reranking
│   │   └── search.go            # Hybrid search
│   └── vectorstore/
│       ├── qdrant.go            # Qdrant client
│       └── neo4j.go             # Neo4j client
├── migrations/
│   ├── 000001_init.up.sql
│   └── 000001_init.down.sql
├── proto/
│   └── docreader.proto          # gRPC service definition
├── docker-compose.yml           # Production stack
├── docker-compose.dev.yml       # Development infrastructure
├── Makefile
├── go.mod
└── .env.example
```

## Prerequisites

- Go 1.24+
- Node.js 20+
- Docker & Docker Compose
- (Optional) Python 3.11+ for local DocReader development

## Quick Start

### 1. Clone and Setup

```bash
cd /path/to/knowledge-base

# Copy environment file
cp .env.example .env

# Edit .env with your API keys
# Option A: Cloud APIs
#   OPENAI_API_KEY (for embeddings and chat)
#   ANTHROPIC_API_KEY (optional, for Claude support)
# Option B: Local with Ollama (free, no API keys needed)
#   OLLAMA_ENABLE=true (see "Using Ollama" section below)
```

### 2. Start Infrastructure

```bash
# Start PostgreSQL, Redis, Qdrant, and DocReader
docker compose -f docker-compose.dev.yml up -d

# Verify services are running
docker compose -f docker-compose.dev.yml ps
```

### 3. Run Database Migrations

The application auto-migrates on startup, but you can also run migrations manually:

```bash
# Using golang-migrate
migrate -path migrations -database "postgres://postgres:postgres@localhost:5432/knowledge_base?sslmode=disable" up
```

### 4. Start the Backend

```bash
# Install dependencies
go mod download

# Generate protobuf stubs (if needed)
make proto-gen

# Run the server
go run cmd/server/main.go
```

The API server starts at `http://localhost:8080`

### 5. Start the Frontend

```bash
cd frontend

# Install dependencies
npm install

# Start development server
npm run dev
```

The frontend starts at `http://localhost:5173`

## Using Ollama (Free Local Alternative)

If you don't have OpenAI/Anthropic API keys or want to run everything locally without API costs, you can use [Ollama](https://ollama.com/).

### 1. Install Ollama

```bash
# Linux/WSL
curl -fsSL https://ollama.com/install.sh | sh

# macOS
brew install ollama

# Or download from https://ollama.com/download
```

### 2. Pull Required Models

```bash
# Start Ollama service
ollama serve

# In another terminal, pull the models
ollama pull nomic-embed-text   # For embeddings (768 dimensions)
ollama pull llama3.2           # For chat (or any other chat model)
```

### 3. Configure Environment

Update your `.env` file:

```bash
# Disable cloud APIs (or leave keys empty)
OPENAI_API_KEY=
ANTHROPIC_API_KEY=

# Enable Ollama
OLLAMA_ENABLE=true
OLLAMA_BASE_URL=http://localhost:11434
OLLAMA_EMBEDDING_MODEL=nomic-embed-text
OLLAMA_CHAT_MODEL=llama3.2

# Adjust embedding dimensions for nomic-embed-text
EMBEDDING_DIMENSIONS=768
```

### 4. Start the Application

```bash
# Ensure Ollama is running
ollama serve

# Start infrastructure
docker compose -f docker-compose.dev.yml up -d

# Start the Go backend
go run cmd/server/main.go
```

The system use Ollama for both embeddings and chat, running completely locally without any API costs.

### Available Ollama Models

| Model | Type | Size | Notes |
|-------|------|------|-------|
| `nomic-embed-text` | Embedding | 274MB | 768 dimensions, good quality |
| `llama3.2` | Chat | 2GB | Fast, good for most tasks |
| `llama3.2:3b` | Chat | 2GB | Larger context, better quality |
| `mistral` | Chat | 4GB | Alternative chat model |
| `codellama` | Chat | 4GB | Better for code-related queries |

## Configuration

### Environment Variables

| Variable | Description | Default |
|----------|-------------|---------|
| `SERVER_HOST` | API server host | `0.0.0.0` |
| `SERVER_PORT` | API server port | `8080` |
| `DB_HOST` | PostgreSQL host | `localhost` |
| `DB_PORT` | PostgreSQL port | `5432` |
| `DB_USER` | PostgreSQL user | `postgres` |
| `DB_PASSWORD` | PostgreSQL password | `postgres` |
| `DB_NAME` | PostgreSQL database | `knowledge_base` |
| `REDIS_ADDR` | Redis address | `localhost:6379` |
| `QDRANT_HOST` | Qdrant host | `localhost` |
| `QDRANT_PORT` | Qdrant gRPC port | `6334` |
| `QDRANT_COLLECTION` | Qdrant collection name | `knowledge_base` |
| `NEO4J_ENABLE` | Enable Neo4j | `false` |
| `NEO4J_URI` | Neo4j connection URI | `bolt://localhost:7687` |
| `NEO4J_USERNAME` | Neo4j username | `neo4j` |
| `NEO4J_PASSWORD` | Neo4j password | `password` |
| `DOCREADER_ADDR` | DocReader gRPC address | `localhost:50051` |
| `OPENAI_API_KEY` | OpenAI API key | (required*) |
| `OPENAI_BASE_URL` | OpenAI base URL | (optional) |
| `ANTHROPIC_API_KEY` | Anthropic API key | (optional) |
| `OLLAMA_ENABLE` | Enable Ollama for local LLM | `false` |
| `OLLAMA_BASE_URL` | Ollama server URL | `http://localhost:11434` |
| `OLLAMA_EMBEDDING_MODEL` | Ollama embedding model | `nomic-embed-text` |
| `OLLAMA_CHAT_MODEL` | Ollama chat model | `llama3.2` |
| `JWT_SECRET` | JWT signing secret | (required) |

*Not required if using Ollama (`OLLAMA_ENABLE=true`)
| `JWT_EXPIRY` | JWT token expiry | `24h` |
| `UPLOAD_DIR` | File upload directory | `./uploads` |
| `EMBEDDING_MODEL` | Embedding model | `text-embedding-3-small` |
| `EMBEDDING_DIMENSIONS` | Embedding dimensions | `1536` |
| `EMBEDDING_BATCH_SIZE` | Batch size for embeddings | `100` |
| `EMBEDDING_CONCURRENCY_POOL` | Goroutine pool size | `10` |

### Config File

Configuration can also be set via `config/config.yaml`:

```yaml
server:
  host: "0.0.0.0"
  port: 8080

conversation:
  max_history: 10
  context_window: 4000

knowledge_base:
  chunk_size: 500
  chunk_overlap: 50
  top_k: 5
  score_threshold: 0.7
  rerank_top_k: 3

prompts:
  system: |
    You are a helpful AI assistant with access to a knowledge base.
    Answer questions based on the provided context.
    If you don't know the answer, say so.

  context_template: |
    Use the following context to answer the question:

    {{range .Sources}}
    ---
    {{.Content}}
    ---
    {{end}}

  rewrite: |
    Given the conversation history and the latest question,
    rewrite the question to be standalone and clear.

  rerank: |
    Score the relevance of each passage to the query.
    Return JSON array: [{"index": 0, "score": 0.95}, ...]
```

## API Endpoints

### Authentication

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/v1/auth/register` | Register new user |
| POST | `/api/v1/auth/login` | Login and get JWT |
| GET | `/api/v1/auth/me` | Get current user |

### Knowledge Bases

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/v1/knowledge-bases` | Create knowledge base |
| GET | `/api/v1/knowledge-bases` | List user's knowledge bases |
| GET | `/api/v1/knowledge-bases/:id` | Get knowledge base |
| PUT | `/api/v1/knowledge-bases/:id` | Update knowledge base |
| DELETE | `/api/v1/knowledge-bases/:id` | Delete knowledge base |

### Documents

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/v1/knowledge-bases/:kb_id/documents` | Upload document (multipart) |
| GET | `/api/v1/knowledge-bases/:kb_id/documents` | List documents |
| GET | `/api/v1/documents/:id` | Get document |
| DELETE | `/api/v1/documents/:id` | Delete document |

### Chat & Search

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/v1/sessions` | Create chat session |
| GET | `/api/v1/sessions` | List sessions |
| DELETE | `/api/v1/sessions/:id` | Delete session |
| POST | `/api/v1/chat/:session_id` | Chat (SSE streaming) |
| POST | `/api/v1/search` | Search knowledge bases |

### Health

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/health` | Health check |

## Development

### Running Tests

```bash
go test ./...
```

### Makefile Commands

```bash
make run           # Run the Go server
make build         # Build the binary
make dev-infra     # Start dev infrastructure
make docker-up     # Start production stack
make frontend-dev  # Start frontend dev server
make proto-gen     # Generate protobuf stubs
make setup         # Full setup (infra + deps)
```

## Document Processing Flow

1. **Upload**: User uploads file via multipart form
2. **Save**: File saved to disk, metadata stored in PostgreSQL
3. **Parse**: DocReader service extracts text (with OCR if needed)
4. **Chunk**: Text split into overlapping chunks
5. **Embed**: Chunks embedded via OpenAI API (batched, concurrent)
6. **Index**: Vectors stored in Qdrant, optionally entities in Neo4j
7. **Ready**: Document status updated to "ready"

## Troubleshooting

### DocReader Connection Failed

```bash
# Check if DocReader is running
docker compose -f docker-compose.dev.yml logs docreader

# Restart DocReader
docker compose -f docker-compose.dev.yml restart docreader
```

### Qdrant Connection Failed

```bash
# Check Qdrant status
curl http://localhost:6333/health

# Check Qdrant logs
docker compose -f docker-compose.dev.yml logs qdrant
```

### Database Migration Issues

```bash
# Check PostgreSQL logs
docker compose -f docker-compose.dev.yml logs postgres

# Connect to database
docker compose -f docker-compose.dev.yml exec postgres psql -U postgres -d knowledge_base
```

### Missing API Keys

Ensure `.env` contains valid API keys:

```bash
# Option A: Cloud APIs
OPENAI_API_KEY=sk-...
ANTHROPIC_API_KEY=sk-ant-...  # Optional

# Option B: Use Ollama (no API keys needed)
OLLAMA_ENABLE=true

# Always required
JWT_SECRET=your-secret-key-here
```

### Ollama Not Working

```bash
# Check if Ollama is running
curl http://localhost:11434/api/tags

# Start Ollama service
ollama serve

# Check if models are downloaded
ollama list

# Pull required models if missing
ollama pull nomic-embed-text
ollama pull llama3.2
```

### Embedding Dimension Mismatch

If you switch between OpenAI and Ollama embeddings, you may need to recreate the Qdrant collection:

```bash
# Delete existing collection (warning: loses all vectors)
curl -X DELETE http://localhost:6333/collections/kb_embeddings

# Restart the application to recreate with correct dimensions
go run cmd/server/main.go
```

OpenAI uses 1536 dimensions, Ollama nomic-embed-text uses 768 dimensions.

## License

MIT
