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
| AI providers | OpenAI, Anthropic Claude, Google Gemini, DeepSeek, Ollama (local) |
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
make dev-infra-reranker  # optional cross-encoder reranker (off by default; the eval uses it when it runs)
make docker-up        # start the full production stack
make docker-down      # stop the full stack
make frontend-dev     # start the Vite dev server
make frontend-build   # type-check and build the frontend
make check            # run what CI runs: Go, DocReader and frontend checks
make test             # run Go tests
make lint             # run golangci-lint
make proto-gen        # regenerate protobuf stubs
make setup            # first-time setup
```

## Troubleshooting

```bash
docker compose -f docker-compose.dev.yml logs docreader   # parsing issues
docker compose -f docker-compose.dev.yml logs qdrant      # vector issues
docker compose -f docker-compose.dev.yml logs reranker    # only with make dev-infra-reranker; first start downloads the model
curl http://localhost:11434/api/tags                       # Ollama models
```

Embedding providers use different dimensions, so collections are namespaced
(e.g. `kb_embeddings_768` vs `kb_embeddings_1536`). Switching the embedding
provider or model (for example to `EMBEDDING_PROVIDER=gemini`) requires
reprocessing every document, even when the dimension stays the same.

## Contributing

Contributions are welcome. If you're new here, start with an issue labelled
[`good first issue`](https://github.com/salmangada/knowledge-base/labels/good%20first%20issue).

### Before you start

- Read [ARCHITECTURE.md](ARCHITECTURE.md) to see how ingestion, retrieval and
  chat fit together.
- For bigger changes (new features, schema changes, new services), open an
  issue first to agree on the approach before writing code.

### Steps

1. **Fork and clone** the repository:
   ```bash
   git clone git@github.com:<your-username>/knowledge-base.git
   cd knowledge-base
   ```

2. **Set up and run locally** (see [Quick Start](#quick-start)):
   ```bash
   make setup        # .env, Go modules, frontend packages
   make dev-infra    # Postgres, Qdrant, DocReader
   make run          # backend on :8080
   ```

3. **Create a branch** from `main`:
   ```bash
   git checkout -b fix/docreader-provenance
   ```

4. **Make your change.** Keep it focused on one issue, and add or update tests
   along with the code.

5. **Check your change** before pushing:
   ```bash
   make check                             # what CI runs: gofmt, build, vet, Go tests,
                                          # DocReader tests, frontend type check and tests
   ```
   `make check` needs the generated proto code (`make proto-gen`), Python with
   `docreader/requirements-dev.txt` (or `make check PYTHON=path/to/python`) and
   `npm install` in `frontend/`. The Postgres, Qdrant and MinIO tests skip
   unless `TEST_DATABASE_URL`, `TEST_QDRANT_ADDR` and `TEST_MINIO_*` are set.
   CI ([.github/workflows/ci.yml](.github/workflows/ci.yml)) runs the same
   checks on every pull request and must pass before merging: Go build, vet,
   gofmt and tests (with Postgres, Qdrant and MinIO, so the integration
   tests run too), the DocReader tests, and the frontend type check and tests.

   The generated Go code in `proto/docreader/` is not committed. Run
   `make proto-gen` after cloning and whenever the `.proto` changes; it needs
   `protoc` 3.21.12 with `protoc-gen-go` v1.36.4 and `protoc-gen-go-grpc`
   v1.5.1, the versions CI uses.

   If you change `proto/docreader.proto`:
   - copy it to `docreader/proto/docreader.proto`; the two files must stay
     identical (CI checks this);
   - run `make proto-gen`;
   - rebuild DocReader with `make dev-infra`.

6. **Commit** using [Conventional Commits](https://www.conventionalcommits.org/):
   ```
   fix(docreader): compute chunk provenance in one pass
   feat(vectorstore): add Qdrant payload indexes
   docs: explain incremental indexing
   ```

7. **Push and open a pull request** against `main`. In the description, include:
   - the issue it closes (`Closes #12`);
   - what changed and why;
   - how you tested it, with before/after numbers for performance work.

### Guidelines

- **Never commit secrets.** API keys belong in Settings (stored per user), not
  in `.env` or code.
- **Database changes go in new migrations.** Add `migrations/00000N_*.up.sql`
  and a matching `.down.sql`, and never edit an existing migration.
- **Measure retrieval changes.** Run the evaluation harness
  (`go run ./cmd/eval`) before and after any change to chunking, embedding,
  search or reranking, and put the results in the PR.

## License

MIT
