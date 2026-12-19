# AI Knowledge Base — Architecture Deep Dive

This document explains the complete data flow, storage, and AI pipeline of the
Knowledge Base system, accurate to the current implementation.

## Table of Contents

1. [System Overview](#system-overview)
2. [Document Ingestion Pipeline](#document-ingestion-pipeline)
3. [DocReader: Parsing & Chunking](#docreader-parsing--chunking)
4. [Chunk Metadata, Questions & Links](#chunk-metadata-questions--links)
5. [Embedding Process](#embedding-process)
6. [Storage: PostgreSQL, Qdrant, Neo4j](#storage-postgresql-qdrant-neo4j)
7. [Hybrid Retrieval](#hybrid-retrieval)
8. [Reciprocal Rank Fusion (RRF)](#reciprocal-rank-fusion-rrf)
9. [Re-ranking](#re-ranking)
10. [Chat Pipeline](#chat-pipeline)
11. [Deep Research](#deep-research)
12. [Keys](#keys)
13. [Model Settings](#model-settings)
14. [Evaluation Harness](#evaluation-harness)
15. [Configuration Reference](#configuration-reference)
16. [Key Fixes & Upgrades](#key-fixes--upgrades)

---

## System Overview

```
                          ┌──────────────────────────────────┐
                          │          Browser (Vue 3)          │
                          │   Documents / Chat / Research     │
                          │   Eval / Settings                 │
                          └────────────────┬─────────────────┘
                                           │ REST + SSE
                                           ▼
                          ┌──────────────────────────────────┐
                          │          Go API Server (Gin)      │
                          │                                  │
                          │  Handlers → Services → Repos      │
                          │                                  │
                          │  DocumentService   (ingestion)   │
                          │  SearchService     (hybrid+RRF)  │
                          │  ChatService       (RAG pipeline)│
                          │  RerankService     (rerank+MMR)  │
                          │  EmbeddingService  (vectors)     │
                          │  SettingsService   (model keys)  │
                          └───────┬──────────┬──────────┬────┘
                                  │          │          │
                 ┌────────────────┘          │          └────────────────┐
                 ▼                           ▼                           ▼
        ┌────────────────┐          ┌────────────────┐          ┌────────────────┐
        │   PostgreSQL   │          │     Qdrant     │          │  Neo4j (opt)   │
        │ metadata + FTS │          │    vectors     │          │   knowledge    │
        │ settings + eval│          │                │          │     graph      │
        └────────────────┘          └────────────────┘          └────────────────┘
                 ▲                           ▲
                 │ gRPC                      │ HTTP
                 │                           │
        ┌────────────────┐          ┌────────────────┐
        │   DocReader    │          │    Reranker    │
        │ Python (parse +│          │ FastAPI cross- │
        │     chunk)     │          │    encoder     │
        └────────────────┘          └────────────────┘
```

Notable: **Redis was removed** (it was unused). Neo4j and the MinerU GPU parser
are optional profiles. Embeddings and LLMs come from OpenAI, Anthropic Claude,
DeepSeek, or Ollama.

---

## Document Ingestion Pipeline

Upload is asynchronous — the HTTP handler returns immediately with a
`pending` document, and a goroutine processes it in the background.

```
┌──────────┐   ┌──────────┐   ┌──────────┐   ┌──────────┐   ┌──────────┐
│  Upload  │──▶│   Save   │──▶│   Parse  │──▶│   Chunk  │──▶│  Embed   │
│  (file)  │   │ (disk+DB)│   │ (DocReader)│  │ (split)  │   │ (vectors)│
└──────────┘   └──────────┘   └──────────┘   └──────────┘   └──────────┘
                                                                   │
                                              ┌────────────────────┴─────────┐
                                              ▼                              ▼
                                     ┌────────────────┐             ┌────────────────┐
                                     │    Qdrant      │             │   PostgreSQL   │
                                     │  store vectors │             │  store chunks  │
                                     └────────────────┘             └────────────────┘
```

`internal/service/document.go` → `processDocument`:

```go
// 1. read file
// 2. parse via DocReader gRPC
// 3. build chunk records
// 4. link chunks (prev/next)
// 5. generate questions per chunk (LLM)
// 6. embed enriched text
// 7. store chunks in Postgres
// 8. upsert vectors in Qdrant
// 9. optional Neo4j entities / resume profile
// 10. mark document ready
```

Document status lifecycle: `pending → processing → ready | failed`.

---

## DocReader: Parsing & Chunking

The Go API never parses files itself. It sends raw bytes to the Python
**DocReader** over gRPC (`docreader/server.py`).

### Parser chain by file type

| Type | Primary parser | Fallback(s) |
|---|---|---|
| PDF | MinerU (GPU, optional) | `pymupdf4llm` → RapidOCR (scanned) → MarkItDown |
| DOCX | MarkItDown | `python-docx` |
| XLSX/CSV | MarkItDown | `openpyxl` / `csv` |
| Image | RapidOCR | — |
| TXT/Markdown | encoding-tolerant decode | — |

PDF page markers: `pymupdf4llm` runs per page and the parser inserts
`<!-- PAGE n -->` markers, which the server uses to derive page provenance.

### Chunking (`docreader/splitter.py`)

```
Original document
        │
        ▼
┌─────────────────────────────────────────────┐
│            TextSplitter                     │
│  chunk_size   = 512 characters              │
│  chunk_overlap = 50 characters              │
│                                             │
│  Protected units (never split mid-way):     │
│   • Markdown tables                         │
│   • Fenced code blocks                      │
│   • Math blocks ($$...$$)                   │
│   • Images / links                          │
│   • Heading + the paragraph after it        │
└─────────────────────────────────────────────┘
        │
        ▼
┌──────────┐ ┌──────────┐ ┌──────────┐ ┌──────────┐
│  Chunk 0 │ │  Chunk 1 │ │  Chunk 2 │ │  Chunk 3 │
└──────────┘ └──────────┘ └──────────┘ └──────────┘
        └────── 50-char overlap ──────┘
```

The splitter also normalizes lightly: it trims the text and collapses runs of
3+ newlines to a single blank line. It intentionally does **not** lowercase or
strip punctuation (those carry meaning for embeddings).

---

## Chunk Metadata, Questions & Links

Each `DocChunk` carries JSON metadata. DocReader fills page/section/offsets;
the Go service adds LLM-generated questions.

```json
{
  "page": 2,
  "section": "Work Experience",
  "start": 1842,
  "end": 2356,
  "questions": ["What was Kafka built to solve?", "Why is Kafka low latency?"]
}
```

### Index-time generated questions (HyDE)

`document.go` → `enrichChunksWithQuestions` asks the LLM, in batches of 10
chunks, to generate 1–3 questions each chunk answers. Those questions are:

1. included in the embedding input (so the vector matches query wording), and
2. included in the rerank passage (so the reranker has more signal).

### Linked chunks

Migration `000005` adds `prev_chunk_id` and `next_chunk_id` to `chunks`.
`document.go` links chunks in document order:

```go
for i := range chunks {
    if i > 0 { chunks[i].PrevChunkID = chunks[i-1].ID }
    if i < len(chunks)-1 { chunks[i].NextChunkID = chunks[i+1].ID }
}
```

This lets chat expand a short hit with true neighbors, even when chunks are
non-contiguous (e.g. image captions interleaved with text).

---

## Embedding Process

`internal/service/embedding.go`:

| Provider | Model | Dimensions |
|---|---|---|
| OpenAI | `text-embedding-3-small` | 1536 |
| Ollama | `nomic-embed-text` | 768 (auto-detected at startup) |
| OpenAI-compatible | `EMBEDDING_MODEL` | `EMBEDDING_DIMENSIONS` |

Provider selection: `EMBEDDING_PROVIDER` (`auto` or empty means OpenAI; set
`ollama` explicitly for Ollama). The deployment fixes the model and dimension;
the API key is the user's own (see [Keys](#keys)).

### Contextual enrichment

Before embedding, `buildEmbeddingText` prepends context to the raw chunk:

```text
Document: Kafka.pdf
Section: Design Goals
Questions:
- What was Kafka built to solve?
<chunk content>
```

The original chunk text is still what gets stored and shown — only the
embedding input is enriched.

### Batching

`BatchEmbedWithPool` splits chunks into batches (`BATCH_EMBED_SIZE`, default 5)
and submits them to a goroutine pool (`CONCURRENCY_POOL_SIZE`, default 5).
Vectors are then upserted into Qdrant in groups of 40.

---

## Storage: PostgreSQL, Qdrant, Neo4j

### PostgreSQL (source of truth)

| Table | Purpose |
|---|---|
| `users` | accounts + bcrypt-hashed passwords |
| `knowledge_bases` | name, description, `type` (`general`/`resume`), doc count |
| `documents` | file metadata, status, error message, chunk count |
| `chunks` | content, index, token count, metadata JSON, prev/next links |
| `sessions` / `messages` | chat history + references |
| `resume_profiles` | structured resume fields (LLM-extracted) |
| `user_settings` | per-user provider keys (AES-GCM) + defaults |
| `eval_jobs` | async evaluation jobs + reports |

Full-text: migration `000002` adds `search_vector tsvector`, a GIN index, and a
trigger that keeps it updated from `content`.

### Qdrant (vectors)

```
Collection: kb_embeddings_1536   (or _768, depending on dimension)

Point {
  id:      <chunk uuid>
  vector:  [0.023, -0.156, ...]
  payload: {
    content:           "...",
    document_id:       "...",
    knowledge_base_id: "...",
    chunk_id:          "...",
    chunk_index:       2,
    metadata:          "{page, section, start, end, questions}"
  }
}
```

Collections are namespaced by dimension, so switching embedding providers
creates a new collection rather than corrupting an existing one.

### Neo4j (optional)

Entities extracted by the LLM (people, orgs, skills, concepts) and their
relationships are stored for graph retrieval. For resume KBs, typed relations
such as `HAS_SKILL`, `WORKED_AT`, `STUDIED_AT` are created.

---

## Hybrid Retrieval

`internal/service/search.go` → `HybridSearch(query, kbIDs, topK)`:

```
Query
  │
  ├── 1. Embed query
  ├── 2. resolveCandidateDocIDs (resume routing)
  │
  ├─────────────────────────────── parallel ──────────────────────────────┐
  │                                                                        │
  ▼                                    ▼                                    ▼
┌──────────────────┐          ┌──────────────────┐          ┌──────────────────┐
│  Qdrant (vector) │          │ Postgres (keyword)│          │  Neo4j (graph)   │
│ cosine ≥ 0.3     │          │ websearch_to_tsquery│          │ entity match     │
└──────────────────┘          └──────────────────┘          └──────────────────┘
  │                                    │                                    │
  └────────────────────────────────────┴────────────────────────────────────┘
                                        │
                                        ▼
                          ┌──────────────────────────┐
                          │  Query expansion (if low │
                          │  recall) + re-search     │
                          └──────────────────────────┘
                                        │
                                        ▼
                          ┌──────────────────────────┐
                          │   Reciprocal Rank Fusion │
                          └──────────────────────────┘
                                        │
                                        ▼
                               top-K candidates
```

### Vector search

Qdrant compares the query vector with chunk vectors using **cosine similarity**
and drops anything below `vector_threshold` (0.3). Payload filters enforce the
knowledge base (and document IDs when resume routing scopes the query).

### Keyword search

`internal/repository/queries.go`:

```sql
SELECT ..., ts_rank(search_vector, websearch_to_tsquery('english', $1)) AS rank
FROM chunks
WHERE search_vector @@ websearch_to_tsquery('english', $1)
  AND knowledge_base_id = ANY($2)
ORDER BY rank DESC
LIMIT $3
```

- `to_tsvector('english', content)` tokenizes, removes stopwords, and stems.
- `websearch_to_tsquery` treats words as OR terms, honors quoted phrases, and
  supports `-exclude`.
- `ts_rank` scores matches (higher for more matched terms and close proximity).
- `normalizeKeywordScores` maps ranks to 0..1 using 5th/95th percentile bounds
  so outlier scores don't squash the distribution.

### Graph search

`searchGraph` tokenizes the query, asks Neo4j for matching entities, and
renders each entity plus its relations. Graph results get a fixed placeholder
score of `0.7` — RRF ignores the magnitude and uses only the order.

### Query expansion (no LLM)

Triggered when vector recall is below `topK/2`:

1. `expandQueries` produces up to 5 variants: stopword-removed, question-word
   stripped, quoted phrases, and delimiter-split segments.
2. `expandAndSearch` lowers the vector threshold to `0.7 × threshold` (floor 0.1)
   and re-searches each variant.

The stopword list lives in `search.go` and is used **only** for expansion.

### Resume routing

`resolveCandidateDocIDs` checks whether a candidate's full/last/first name
appears in the query and scopes the Qdrant search to that candidate's
documents.

---

## Reciprocal Rank Fusion (RRF)

`fuseRRF` combines the source lists without trusting raw score magnitudes:

```go
const k = 60
// for each source, sort by its own score; add 1/(k + rank) to the chunk total
// if the same chunk appears in multiple sources, its contributions sum
```

### Worked example

Query: **"What year was the refund policy last updated?"**

Vector list: `A` (0.82), `B` (0.78), `C` (0.71)
Keyword list: `C` (0.85), `D` (0.4)

| Chunk | Vector rank | Keyword rank | Calculation | RRF score |
|---|---|---|---|---|
| A | 1 | — | 1/61 | 0.0164 |
| B | 2 | — | 1/62 | 0.0161 |
| C | 3 | 1 | 1/63 + 1/61 | 0.0323 |
| D | — | 2 | 1/62 | 0.0161 |

Final order: **C → A → B ≈ D**. Consensus across sources beats a single
high raw score.

---

## Re-ranking

`internal/service/rerank.go` runs after retrieval:

```
Hybrid results (up to 20)
        │
        ├── 1. Dedupe near-identical chunks (normalized MD5)
        ├── 2. Build enriched passage: section + content + questions
        ├── 3. Score via cross-encoder (fallback: LLM reranker)
        ├── 4. Composite score + position prior
        ├── 5. Threshold filter (LLM path only)
        └── 6. MMR → top 5
```

### Cross-encoder service

`reranker/server.py` is a FastAPI service running
`cross-encoder/ms-marco-MiniLM-L-6-v2` (sentence-transformers). It preloads the
model at startup and exposes `POST /rerank`:

```json
{"query": "...", "documents": ["...", "..."]}
→ {"scores": [8.34, -7.36]}
```

The Go client (`internal/service/crossencoder.go`, 120s timeout) applies a
sigmoid so raw logits become 0..1 probabilities, and falls back to the LLM
reranker if the service is down.

### Composite score

```text
composite = clamp01( (0.6*modelScore + 0.3*baseScore + 0.1*sourceWeight) * positionPrior )
```

- `modelScore` — cross-encoder probability or LLM relevance (0..1).
- `baseScore` — the RRF score from retrieval.
- `sourceWeight` — 1.0 vector, 0.95 keyword, 0.9 graph, 0.85 history.
- `positionPrior = 1 + clamp(1 - start/(end+1), -0.05, 0.05)` — a gentle boost
  for earlier-in-document chunks.

### MMR (Maximal Marginal Relevance)

`applyMMR` selects `rerank_top_k` results, balancing relevance vs. diversity:

```text
mmr = λ * relevance - (1 - λ) * maxSimilarityToSelected      (λ = 0.7)
```

Example: with candidates A (0.90), B (0.88, 80% similar to A), C (0.85, 20%
similar), MMR picks A first, then C (diverse) before B.

---

## Chat Pipeline

`internal/service/chat.go` → `StreamChat`:

```
Load history → Rewrite query → HybridSearch → Add history refs
     → Rerank → Merge/expand → Filter top-K → Format context
     → Stream answer (SSE) → Save messages
```

### Streamed events

`POST /api/v1/chat/:session_id` streams Server-Sent Events. Each event is
`{"type": ..., "data": ...}`:

| Type | Data | When |
|---|---|---|
| `thinking` | `{content}` — a stage label | "Understanding your question", "Searching your knowledge base", "Ranking N passages", "Writing the answer" |
| `references` | `{references: [...]}` — chunk text, `document_title`, `chunk_index`, `match_type`, `score` | Once, before the answer |
| `stream` | `{content}` — answer tokens | Repeatedly |
| `complete` / `error` | — / `{message}` | Once, at the end |

The research endpoint (`POST /api/v1/research/chat`) uses the same format, with
`web_sources` in place of `references`. It also accepts an optional `history`
(the earlier turns of the thread, capped at 8 messages); when present, the
follow-up question is rewritten into a standalone search query first.

### Answer format

The system prompts ask the model for scannable markdown (headings, lists,
bold key terms, tables, fenced code), inline `[n]` citations that match the
source numbers in the context, and a trailing `:::followups` block of 2–3
suggested next questions. The UI renders citations as hoverable chips and the
follow-ups as clickable suggestions; `StripFollowups` removes that block before
an answer is reused as conversation history.

Research threads are stored in the browser (`localStorage`, per user), since
the research endpoint also serves signed-out users.

### Merge & expand

`mergeAndExpandChunks`:

1. If a hit is short (< 350 chars), walk `prev_chunk_id` / `next_chunk_id`
   (radius 2 each side) and join with `concatNoOverlap` (removes overlapping
   suffix/prefix), capped at 850 chars.
2. Merge adjacent chunks from the same document when their indexes are
   consecutive.

---

## Deep Research

`internal/service/deepresearch` produces a long, cited Markdown report from a
question, using the web, the user's knowledge bases, or both. It is a background
job, not a chat turn: `POST /api/v1/research/reports` returns `202` and the
browser watches the run over SSE. Presets (`quick`, `standard`, `deep`) and the
hard per-run caps live under `deep_research:` in `config/config.yaml`.

```
 question, KBs, engine, preset
        ▼
   Scout ──▶ Plan            outline JSON: title, sections, queries
                │  one worker per section, at most 3 at once
     ┌──────────┼──────────┐
     ▼          ▼          ▼
  Section 1  Section 2  Section n
   gather     gather     gather    search web + KB, read pages, rank passages
   notes      notes      notes     atomic claims that cite source ids
   gap?       gap?       gap?      at most one extra round (not in quick)
   write      write      write     markdown with inline [n] citations
     └──────────┼──────────┘
                ▼
            Assemble             intro + conclusion (streamed), citations
                ▼                renumbered, reference list built in code
        saved report (Markdown)
```

- **Citations.** The model only ever cites source ids it was given. Citations
  are renumbered in order of appearance and the reference list is built in
  code, so the model cannot invent a source.
- **Page reading.** Web pages are read through an SSRF-guarded fetcher
  (private, loopback, link-local, CGNAT, NAT64 and other special-purpose
  ranges are blocked at dial time, 10 s timeout, 2 MB cap, at most 3
  redirects). At most 60k characters of each source are split into passages,
  and BM25 picks at most 150 of them for the cross-encoder. If the search provider already returns full page
  text (Tavily `raw_content`), that is used instead of fetching. Both count
  toward `pages_read`; only fetches count against `max_pages`.
- **Who pays.** Deep research runs only on the user's **own** model key (a key
  saved in Settings, or their own Ollama URL). It never falls back to the
  server's Ollama: `POST /reports` answers `400` "Deep research uses your own
  API key. Add one in Settings." when none resolves, and the runner resolves
  the client once at start. Web search uses the user's own search keys
  (Tavily, SerpAPI, Brave; or the deployment's `SEARXNG_URL`), capped by
  `max_web_searches`. Runs over knowledge bases also need the user's embedding
  key. KB-only runs make no paid search calls.
- **Limits.** One active run per user, `max_concurrent_runs` (2) server-wide,
  `run_timeout` 15m ("Took too long").
- **Single instance.** The runner keeps live runs and their SSE subscribers in
  process memory, and enforces the per-user and server-wide limits with
  in-process state. Run one app instance. Scaling out needs a shared lock and
  event fan-out first. On startup, any report still `queued` or `running` is
  marked `failed` with "Interrupted by a server restart"; runs are not resumed.
  On a graceful shutdown (SIGINT/SIGTERM) active runs are cancelled first and
  marked `failed` with "Interrupted by a server shutdown", with an `error`
  event so open streams end.
- **No evidence, no prose.** A section whose notes come back empty (after one
  retry of unparseable notes JSON) is written as "Not enough sources were found
  for this section." without calling the writer. If no section ends with
  notes (each is that placeholder or failed), the run fails with "Couldn't
  gather enough sources to write a report" and nothing is assembled. If every
  search in a run failed, the run fails with "Web search failed" (or
  "Knowledge base search failed") instead of completing; when a provider
  refused the key it says so instead: "<Engine> rejected your key" (the same
  wording as quick research) or "Embedding key was rejected".

---

## Keys

No paid API key lives in `.env`. Each user saves their own in Settings
(embeddings, model providers, search engines), encrypted with AES-GCM. At the
start of a request `SettingsService.WithUserKeys` decrypts them and carries
them in the request context (`llm.WithClients`, an embedding key, a search
registry); services read only from the context, never from config.

| Capability | Ready when |
|---|---|
| `embedding` | user saved an embedding key, or the deployment's embeddings need no key (Ollama, keyless openai-compatible) |
| `model` | personal model key, personal Ollama URL, or the server's Ollama is enabled |
| `personal_model` | as `model`, but the server's Ollama does not count |
| `search` | user saved a search key, or `SEARXNG_URL` is set |

Chat needs `embedding` and `model`; quick research `model` and `search`; deep
research `personal_model` plus `search` (web) and/or `embedding` (KBs).

Document status flow:

```
upload ─┬─ embedding ready ──▶ pending ─▶ processing ─▶ ready | failed
        └─ not ready ────────▶ awaiting_key
awaiting_key | failed ── Process ──▶ pending ─▶ …
```

---

## Model Settings

`internal/service/settings.go` + `internal/handler/settings.go`:

- `GET /api/v1/settings` returns provider status (configured or not), masked
  key hints, models, and base URLs — never the raw keys.
- `PUT /api/v1/settings` stores keys encrypted with **AES-GCM** (key derived
  from `JWT_SECRET`) and the default provider/model.
- Chat/research attach per-user clients via context (`SettingsService.WithUserKeys`
  → `llm.WithClients`). There is no fallback to server env keys.

Providers: OpenAI, Anthropic Claude, DeepSeek, Ollama.

---

## Evaluation Harness

`internal/evaldata/golden.json` → `internal/service/eval.go`:

```json
{
  "default_kb_ids": [],
  "queries": [
    { "query": "What year was the refund policy last updated?", "evidence": ["2024"] }
  ]
}
```

Relevance is binary: a retrieved chunk is relevant if it contains any
`evidence` substring (normalized: lowercase, punctuation stripped, whitespace
collapsed).

Metrics per stage (retrieval and after rerank):

```text
Hit@K        = queries with a relevant chunk in top K / evaluated
MRR          = mean( 1 / firstRelevantRank )
Precision@K  = mean( relevant@K / K )
nDCG@K       = DCG / IDCG
MAP          = mean average precision
```

### Async jobs

- `POST /api/v1/eval/jobs` — start a job (returns `pending` immediately).
- `GET /api/v1/eval/jobs` — list recent jobs.
- `GET /api/v1/eval/jobs/:id` — fetch a job.

Jobs run in a goroutine and transition `pending → processing → completed |
failed`, persisting the report in `eval_jobs`. The UI polls every 6 seconds.
The CLI remains available via `go run ./cmd/eval`.

---

## Configuration Reference

| Parameter | Description | Default |
|---|---|---|
| `chunk_size` | characters per chunk | 512 |
| `chunk_overlap` | overlapping characters | 50 |
| `embedding_top_k` | retrieval candidates fed to rerank | 20 |
| `rerank_top_k` | chunks kept after rerank/MMR | 5 |
| `vector_threshold` | minimum cosine similarity | 0.3 |
| `rerank_threshold` | minimum composite score (LLM path) | 0.5 |
| `max_rounds` | conversation history turns | 5 |
| `enable_rewrite` | LLM query rewrite | true |
| `enable_rerank` | reranking enabled | true |
| `enable_query_expansion` | local query expansion | true |
| `BATCH_EMBED_SIZE` | embeddings per batch | 5 |
| `CONCURRENCY_POOL_SIZE` | embedding goroutine pool | 5 |
| `RERANKER_URL` | cross-encoder endpoint | empty = LLM fallback |

---

## Key Fixes & Upgrades

- Consolidated duplicate schema into embedded, idempotent migrations
  (`000001`–`000006`).
- Fixed the `search_vector` sqlx scan bug by selecting explicit chunk columns.
- Removed unused Redis; dev stack = Postgres + Qdrant + DocReader (+ optional
  Reranker, Neo4j, MinerU).
- Provider-agnostic embeddings with auto-detected Ollama dimension.
- Lazy, retrying DocReader gRPC client with a nil guard.
- Cross-encoder rerank service with LLM fallback, sigmoid normalization,
  position prior, candidate dedupe, and over-fetch.
- Generated questions, linked chunks, and enriched passages (WeKnora-inspired).
- `websearch_to_tsquery` + percentile keyword normalization.
- Async, persisted evaluation jobs with MRR / Hit@k / Precision / nDCG / MAP.
