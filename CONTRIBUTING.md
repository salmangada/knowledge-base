# Contributing

Thanks for helping out! Bug fixes, docs, tests and new features are all welcome.

**New here?** Pick an issue labelled
[`good first issue`](https://github.com/salmangada/knowledge-base/labels/good%20first%20issue).
Each one is small, explains the problem and says when it's done.

## Before you start

- Read [ARCHITECTURE.md](ARCHITECTURE.md) to see how ingestion, retrieval and
  chat fit together.
- For a bigger change (a new feature, a schema change, a new service), open an
  issue first so we can agree on the approach before you write code.
- Comment on the issue you're taking, so two people don't do the same work.

## Set up

You need Go 1.26+, Node.js 20+, Docker, and Python 3.11+ for the DocReader tests.

```bash
git clone git@github.com:<your-username>/knowledge-base.git
cd knowledge-base
make setup        # creates .env, installs Go modules and frontend packages
make proto-gen    # generates the gRPC code (not committed)
make dev-infra    # starts Postgres, Qdrant, Neo4j, MinIO and DocReader in Docker
make run          # backend on http://localhost:8080
make frontend-dev # frontend on http://localhost:5173
```

`make proto-gen` needs `protoc` 3.21.12 with `protoc-gen-go` v1.36.4 and
`protoc-gen-go-grpc` v1.5.1, the versions CI uses.

## Make your change

1. Create a branch from `main`, e.g. `fix/docreader-page-markers`.
2. Keep the change focused on one issue.
3. Add or update tests along with the code.
4. Run what CI runs:
   ```bash
   make check
   ```
   This runs gofmt, build, vet, the Go tests, the DocReader tests, and the
   frontend type check and tests. Point it at another Python with
   `make check PYTHON=path/to/python`. The Postgres, Qdrant and MinIO tests are
   skipped unless `TEST_DATABASE_URL`, `TEST_QDRANT_ADDR` and `TEST_MINIO_*`
   are set; CI sets them, so they run on every pull request.

## Rules that keep the project healthy

- **Never commit secrets.** Users add API keys in Settings, where they're
  stored encrypted. Keys don't belong in `.env`, code, tests or screenshots.
- **Schema changes go in new migrations.** Add `migrations/0000NN_name.up.sql`
  with a matching `.down.sql`. Never edit a migration that's already merged.
- **Keep the two proto files identical.** If you change
  `proto/docreader.proto`, copy it to `docreader/proto/docreader.proto`, run
  `make proto-gen` and rebuild DocReader with `make dev-infra`. CI checks that
  the two files match.
- **Keep the eval gate green.** Every pull request runs the retrieval eval
  gate: it indexes a fixed set of documents and fails if search scores drop
  below `internal/evaldata/gate/baseline.json`. Run it locally with
  `make eval-gate` (needs `make dev-infra` and Ollama). If a drop is intended,
  run `make eval-baseline`, commit the new baseline and explain why in the
  pull request. For prompt or answer changes, also run `make chat-eval` and
  put the numbers in the pull request.

## Open a pull request

Use [Conventional Commits](https://www.conventionalcommits.org/) for commit
messages:

```
fix(docreader): keep page markers whole when splitting
feat(vectorstore): add Qdrant payload indexes
docs: explain incremental indexing
```

In the pull request description, include:

- the issue it closes (`Closes #12`);
- what changed and why;
- how you tested it, with before/after numbers for performance or retrieval work;
- a screenshot for UI changes.

CI must pass before a pull request can be merged.

## Report a bug or ask for a feature

Open an [issue](https://github.com/salmangada/knowledge-base/issues) and include:

- what you did, what you expected, and what happened instead;
- the logs, with any keys removed (`docker compose logs app docreader`);
- your setup: Docker or local, chat model, embedding provider.

## License

By contributing, you agree that your contributions are licensed under the
[MIT License](LICENSE).
