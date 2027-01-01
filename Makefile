.PHONY: stop stop-backend stop-frontend check chat-eval eval-gate eval-baseline run build dev-infra dev-infra-down dev-infra-reranker dev-infra-gpu graph-rebuild proto-gen test lint loadtest frontend-dev frontend-build docker-up docker-down

# Go backend
run:
	go run cmd/server/main.go

build:
	go build -o knowledge-base cmd/server/main.go

test:
	go test ./... -v

# Run what CI runs: Go format, proto copies, build, vet and race tests;
# DocReader tests; frontend type check and tests. Needs the generated proto
# code (make proto-gen). Postgres, Qdrant and MinIO tests run only when
# TEST_DATABASE_URL / TEST_QDRANT_ADDR / TEST_MINIO_* are set, as in CI.
PYTHON ?= python3
check:
	@test -f proto/docreader/docreader.pb.go || { echo "Generated proto code is missing: run make proto-gen"; exit 1; }
	@unformatted=$$(gofmt -l $$(git ls-files '*.go')); \
		if [ -n "$$unformatted" ]; then echo "Run gofmt -w on:"; echo "$$unformatted"; exit 1; fi
	diff -u proto/docreader.proto docreader/proto/docreader.proto
	go build ./...
	go vet ./...
	go test -race -count=1 ./...
	cd docreader && $(PYTHON) -m pytest -q tests
	cd frontend && npx vue-tsc --noEmit && npm test
	@echo "All checks passed"

lint:
	golangci-lint run ./...

# DocReader load test, e.g. make loadtest ARGS="-gen-mb 2 -c 1,2,4"
chat-eval: ## Score the chat planner and answers on fixed made-up documents (calls the model)
	go run ./cmd/chateval $(ARGS)

loadtest:
	go run ./cmd/loadtest $(ARGS)

# Retrieval quality gate, the same check CI runs (.github/workflows/eval-gate.yml).
# Needs make dev-infra and a local Ollama (0.15.5, like CI). It uses its own
# eval user and Qdrant collection and deletes its knowledge base afterwards.
EVAL_GATE_ENV = EMBEDDING_PROVIDER=ollama OLLAMA_EMBEDDING_MODEL=nomic-embed-text:v1.5 \
	OLLAMA_ENABLE=false QDRANT_COLLECTION=kb_evalgate
eval-gate:
	@set -a; [ -f .env ] && . ./.env; set +a; \
		ollama pull nomic-embed-text:v1.5 >/dev/null && \
		$(EVAL_GATE_ENV) go run ./cmd/evalgate $(ARGS)

# Record new baseline scores after an intended change; commit
# internal/evaldata/gate/baseline.json and explain the change in the PR.
eval-baseline:
	@set -a; [ -f .env ] && . ./.env; set +a; \
		ollama pull nomic-embed-text:v1.5 >/dev/null && \
		$(EVAL_GATE_ENV) go run ./cmd/evalgate -update-baseline $(ARGS)

# Proto generation. The output folder holds only generated (gitignored)
# files, so a fresh clone doesn't have it, and protoc won't create it.
proto-gen:
	mkdir -p proto/docreader
	protoc --proto_path=proto \
		--go_out=proto/docreader --go_opt=paths=source_relative \
		--go-grpc_out=proto/docreader --go-grpc_opt=paths=source_relative \
		docreader.proto

# Development infrastructure (postgres, qdrant, neo4j, minio, docreader; reranker/gpu optional)
dev-infra:
	docker compose -f docker-compose.dev.yml up -d --build

dev-infra-down:
	docker compose -f docker-compose.dev.yml down

# The cross-encoder reranker (off by default; the eval uses it when it is up)
dev-infra-reranker:
	docker compose -f docker-compose.dev.yml --profile reranker up -d --build reranker

# Fill Neo4j again from Postgres, without model calls
graph-rebuild:
	go run ./cmd/graphrebuild

# Development infrastructure with GPU/MinerU support
dev-infra-gpu:
	docker compose -f docker-compose.dev.yml --profile gpu up -d

# Full stack
docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

# Frontend
frontend-dev:
	cd frontend && npm run dev

frontend-build:
	cd frontend && npm run build

# Stop what make run / make frontend-dev started: the process listening on
# the backend port (APP_PORT in .env, default 8080) or the Vite port (5173).
FRONTEND_PORT ?= 5173
BACKEND_PORT ?= $(or $(shell sed -n 's/^APP_PORT=\([0-9]*\).*/\1/p' .env 2>/dev/null),8080)

stop: stop-backend stop-frontend

stop-backend:
	@./scripts/stop-port.sh $(BACKEND_PORT) backend

stop-frontend:
	@./scripts/stop-port.sh $(FRONTEND_PORT) frontend

# Setup (first-time)
setup:
	cp .env.example .env
	go mod tidy
	cd frontend && npm install
	@echo "Setup complete. Edit .env with your API keys, then run 'make dev-infra' and 'make run'"
