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

## Key Environment Variables

| Variable | Purpose |
|---|---|
| `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME` | PostgreSQL connection |
| `QDRANT_HOST`, `QDRANT_PORT`, `QDRANT_COLLECTION` | Qdrant connection |
| `DOCREADER_ADDR` | DocReader gRPC address |
| `OPENAI_BASE_URL` | OpenAI endpoint (keys are saved per user in Settings) |
| `DEEPSEEK_BASE_URL`, `DEEPSEEK_CHAT_MODEL` | DeepSeek endpoint and model |
| `OLLAMA_ENABLE`, `OLLAMA_BASE_URL`, `OLLAMA_EMBEDDING_MODEL`, `OLLAMA_CHAT_MODEL` | Local models |
| `EMBEDDING_PROVIDER` | `auto` (means `openai`), `openai`, `ollama`, `deepseek`, or `openai-compatible` |
| `EMBEDDING_REQUIRES_KEY` | `openai-compatible` only: `false` if the endpoint needs no key (default `true`) |
| `EMBEDDING_MODEL`, `EMBEDDING_DIMENSIONS` | Embedding model + dimension |
| `NEO4J_ENABLE`, `NEO4J_URI`, `NEO4J_USERNAME`, `NEO4J_PASSWORD` | Optional graph |
| `JWT_SECRET` | Auth token signing secret |
| `SEARXNG_URL` | Self-hosted SearXNG engine (e.g. `http://searxng:8080`) |
| `STORAGE_BACKEND` | Where uploaded files go: `minio` (S3-compatible) or `local` (`UPLOAD_DIR`). Files saved before a switch stay readable |
| `MINIO_ENDPOINT`, `MINIO_ACCESS_KEY`, `MINIO_SECRET_KEY`, `MINIO_BUCKET`, `MINIO_USE_SSL` | Object storage; the bucket is created at startup. Console: http://localhost:9001 |
| `RERANKER_MODEL` | Cross-encoder for the reranker (ONNX on CPU, downloaded on first start). Default `jinaai/jina-reranker-v1-turbo-en`; list with `curl localhost:8001/models` |

See `.env.example` for the full list. API keys (OpenAI, Anthropic, DeepSeek, embeddings, Tavily, SerpAPI, Brave) are not environment variables: each user saves their own in Settings.

## Upgrading: keys moved to Settings

- After upgrading, every user (including the admin) adds their keys in Settings. Existing indexed documents keep working: same model, same vectors.
- Remove the old key lines from `.env` (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `DEEPSEEK_API_KEY`, `EMBEDDING_API_KEY`, `TAVILY_API_KEY`, `SERPAPI_KEY`, `BRAVE_API_KEY`, `RESEARCH_SEARCH_PROVIDER`). They are ignored, and the server logs a warning at startup for each one still set.
- Changing `JWT_SECRET` makes every saved key unreadable; users must re-enter them.
- `EMBEDDING_PROVIDER=auto` now means OpenAI; set `ollama` explicitly if you embed with Ollama.

The `deep_research:` block in `config/config.yaml` sets the `quick` / `standard` / `deep` presets (sections, queries, pages and passages per section, gap queries, words per section), the hard per-run caps (`max_llm_calls`, `max_web_searches`, `max_kb_searches`, `max_pages`), concurrency limits and `run_timeout`; the `dr_*` entries under `prompts:` hold its prompts. Deep research always uses the user's own model key (add it in Settings). Web runs also need a search key, or the server's SearXNG (`SEARXNG_URL`); knowledge-base-only runs need the embedding key and no search key; runs over both need both. It assumes a single app instance. See `ARCHITECTURE.md`.

## API Overview

- `POST /api/v1/auth/register`, `POST /api/v1/auth/login`, `GET /api/v1/auth/me`
- `POST/GET/PUT/DELETE /api/v1/knowledge-bases`
- `POST /api/v1/knowledge-bases/:id/documents` — upload (multipart)
- `POST /api/v1/sessions`, `POST /api/v1/chat/:session_id` — chat (SSE)
- `POST /api/v1/search` — hybrid search
- `GET/PUT /api/v1/settings` — model providers, keys, defaults
- `GET/POST /api/v1/eval` — run retrieval evaluation
- `GET /health`

## Evaluation & Roadmap

- Golden dataset: `internal/evaldata/golden.json`
- Run from CLI: `go run ./cmd/eval`
- Or use the Eval page in the UI (can upload a custom dataset)
- See `ROADMAP.md` for the staged improvement plan.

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
