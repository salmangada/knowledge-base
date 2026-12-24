.PHONY: chat-eval run build dev-infra dev-infra-down dev-infra-reranker dev-infra-gpu proto-gen test lint loadtest frontend-dev frontend-build docker-up docker-down

# Go backend
run:
	go run cmd/server/main.go

build:
	go build -o knowledge-base cmd/server/main.go

test:
	go test ./... -v

lint:
	golangci-lint run ./...

# DocReader load test, e.g. make loadtest ARGS="-gen-mb 2 -c 1,2,4"
chat-eval: ## Score the chat planner and answers on fixed made-up documents (calls the model)
	go run ./cmd/chateval $(ARGS)

loadtest:
	go run ./cmd/loadtest $(ARGS)

# Proto generation
proto-gen:
	protoc --proto_path=proto \
		--go_out=proto/docreader --go_opt=paths=source_relative \
		--go-grpc_out=proto/docreader --go-grpc_opt=paths=source_relative \
		docreader.proto

# Development infrastructure (postgres, qdrant, docreader; neo4j/reranker/gpu optional)
dev-infra:
	docker compose -f docker-compose.dev.yml up -d --build

dev-infra-down:
	docker compose -f docker-compose.dev.yml down

# The cross-encoder reranker (off by default; the eval uses it when it is up)
dev-infra-reranker:
	docker compose -f docker-compose.dev.yml --profile reranker up -d --build reranker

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

# Setup (first-time)
setup:
	cp .env.example .env
	go mod tidy
	cd frontend && npm install
	@echo "Setup complete. Edit .env with your API keys, then run 'make dev-infra' and 'make run'"
