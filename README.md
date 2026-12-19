# AI Knowledge Base

A RAG (Retrieval-Augmented Generation) system built with Go and Vue. Upload documents (PDF, DOCX, XLSX, images, and more), and the app extracts, chunks, embeds, and lets you chat or search over them. This is a learning project.

## Tech Stack

| Layer | Technology |
|---|---|
| Backend | Go 1.24, Gin, sqlx |
| Frontend | Vue 3, TypeScript, Tailwind CSS v4, Pinia |
| Metadata store | PostgreSQL 16 |
| Vector store | Qdrant |
| Graph (optional) | Neo4j |
| Document parsing | Python DocReader (gRPC): pymupdf4llm, RapidOCR, MarkItDown |
| AI providers | OpenAI, Anthropic Claude, DeepSeek, Ollama (local) |
| Embeddings | OpenAI `text-embedding-3-small`, Ollama `nomic-embed-text`, OpenAI-compatible endpoints |

## Features

- Multi-format ingestion with OCR fallback for scanned files
- Hybrid retrieval: vector + keyword + graph, fused with Reciprocal Rank Fusion
- LLM reranking with MMR for diversity
- Provider-agnostic embeddings with auto-detected dimensions and contextual chunk enrichment
- Evaluation harness (hit@k, MRR, precision@k)
- Streaming chat and web research with citations

## Quick Start

Prerequisites: Go 1.24+, Node.js 20+, Docker & Docker Compose.

```bash
# 1. Configure environment
cp .env.example .env
# edit .env as needed (API keys are added per user in Settings, not here)

# 2. Start infrastructure (Postgres, Qdrant, DocReader)
make dev-infra

# 3. Run the backend (http://localhost:8080)
make run

# 4. Run the frontend (http://localhost:5173)
cd frontend && npm install && npm run dev
```

The database auto-migrates on backend startup.

## Local-only with Ollama

No API keys required (embeddings run on Ollama when `EMBEDDING_PROVIDER=ollama`):

```bash
ollama pull nomic-embed-text
ollama pull llama3.2
```

In `.env`:

```bash
OLLAMA_ENABLE=true
EMBEDDING_PROVIDER=ollama
```

The embedding dimension is auto-detected at startup.

## Makefile Commands

```bash
make run              # run the Go server
make build            # build the binary
make dev-infra        # start dev infra (rebuilds DocReader)
make dev-infra-down   # stop dev infra
make dev-infra-gpu    # dev infra + MinerU GPU profile
make docker-up        # start the full production stack
make docker-down      # stop the full stack
make frontend-dev     # start the Vite dev server
make frontend-build   # type-check and build the frontend
make test             # run Go tests
make lint             # run golangci-lint
make proto-gen        # regenerate protobuf stubs
make setup            # first-time setup
```

## Troubleshooting

```bash
docker compose -f docker-compose.dev.yml logs docreader   # parsing issues
docker compose -f docker-compose.dev.yml logs qdrant      # vector issues
docker compose -f docker-compose.dev.yml logs reranker    # first start downloads the model (can take a minute)
curl http://localhost:11434/api/tags                       # Ollama models
```

Embedding providers use different dimensions, so collections are namespaced
(e.g. `kb_embeddings_768` vs `kb_embeddings_1536`). Switching providers requires
re-uploading documents.

## License

MIT
