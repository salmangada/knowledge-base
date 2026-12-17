# Knowledge Base RAG — Improvement Roadmap

This is a staged plan to take the current, working RAG from "basic" to accurate,
measurable, and production-grade. The project is a learning vehicle, so each
phase lists what you will learn and a concrete exit criterion.

## Current state (baseline)

The pipeline already includes:

- DocReader parsing with fallbacks (pymupdf4llm -> RapidOCR -> MarkItDown)
- Structure-aware chunking (512 chars, 50 overlap)
- Provider-agnostic embeddings (OpenAI / Ollama, auto-detected dimensions)
- Hybrid retrieval (Qdrant cosine + Postgres full-text + optional Neo4j graph)
- LLM reranking with composite scoring + MMR, query rewrite and expansion

Known weaknesses:

- No evaluation loop, so changes cannot be measured.
- Chunks carry no metadata (page, section, file type).
- Retrieval fusion is ad-hoc rather than principled.
- Reranking uses a generative LLM instead of a purpose-built cross-encoder.
- Embeddings are raw chunk text with no document context.

## Phase 0 — Evaluation harness (foundation)

What: a golden dataset plus an automated way to measure recall@k, MRR, and
precision@k.

Why: you cannot improve accuracy you do not measure.

Tasks:

- Add `internal/evaldata` with an embedded golden dataset.
- Add `internal/service/eval.go` that runs the dataset through `SearchService`
  and computes metrics.
- Add `cmd/eval` CLI and a `GET /api/v1/eval` endpoint for the UI.

Learning: recall vs. precision, Mean Reciprocal Rank, binary relevance.

Exit criterion: run `go run ./cmd/eval` and get a baseline score.

## Phase 1 — Chunk metadata

What: attach page number and section heading to every chunk.

Why: metadata enables filtering, better context, and richer UI.

Tasks:

- DocReader emits page markers and computes a section heading per chunk.
- Store real JSON in `chunks.metadata` instead of `"{}"`.
- Add page/section to Qdrant payload and expose it in the document drawer UI.

Learning: why chunk boundaries and provenance matter for retrieval quality.

## Phase 2 — Better embeddings

What: make the embedding input more informative.

Tasks:

- Prepend document title and section heading to chunk text before embedding
  (keep the original chunk text for storage/display).
- Tune chunk size using the Phase 0 harness.
- Add proper dense + sparse fusion (see Phase 3).

Learning: dense vs. lexical retrieval, and why combining them wins.

## Phase 3 — Retrieval fusion

Status: RRF implemented; threshold calibration is ongoing via the eval harness.

Tasks:

- ~~Implement Reciprocal Rank Fusion (RRF) across vector, keyword, and graph.~~
- Add query classification/routing (general vs. resume).
- Calibrate thresholds from the eval harness.

Learning: why unnormalized score mixing is fragile, and how RRF fixes it.

## Phase 4 — Reranking upgrade

Status: Cross-encoder reranker implemented with LLM fallback.

Tasks:

- ~~Add a local cross-encoder reranker (e.g. `bge-reranker-base`) with LLM fallback.~~
- Two-stage retrieval: over-fetch candidates, then rerank.
- Tune MMR lambda from eval results.

Learning: bi-encoder vs. cross-encoder trade-offs.

## Phase 5 — Observability and feedback

Tasks:

- Trace each query (rewrite, expansion, candidates, rerank, answer).
- Add thumbs-up/down on answers and feed them back into the eval set.

Learning: how to debug "why did the system return this?".

## Phase 6 — Advanced RAG

Tasks:

- Query decomposition for multi-hop questions.
- Self-RAG/reflection (assess retrieved context before answering).
- Sentence-level citations.
- Resume graph disambiguation and co-reference.

## Phase 7 — Product hardening

Tasks:

- Rate limiting and request caching.
- Async ingestion queue and idempotent uploads.
- Cost/quality controls and model tiering.

## Suggested 90-day plan

| Weeks | Phase | Exit criterion |
|-------|-------|----------------|
| 1-2   | 0     | Baseline metrics captured |
| 2-4   | 1 + 2 | Measurable recall gain |
| 4-6   | 3     | RRF + calibrated thresholds |
| 6-8   | 4     | Cheaper, higher-MRR reranking |
| 8-10  | 5     | Can explain any bad answer |
| 10-12 | 6     | Grounded, multi-hop answers |
