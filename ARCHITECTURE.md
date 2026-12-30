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
15. [Load Testing DocReader](#load-testing-docreader)
16. [Configuration Reference](#configuration-reference)
17. [Key Fixes & Upgrades](#key-fixes--upgrades)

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
Google Gemini, DeepSeek, or Ollama.

---

## Document Ingestion Pipeline

Upload is asynchronous: the HTTP handler stores the file, inserts a `pending`
document and returns. A pool of ingest workers (`internal/service/ingest.go`)
processes queued documents in the background.

### Upload checks (`DocumentService.Upload`)

1. Owner, file type and size (`MAX_FILE_SIZE_MB`).
2. Limits: at most `MAX_DOCS_PER_KB` documents in one knowledge base and
   `MAX_STORAGE_MB_PER_USER` of files per user (0 turns a limit off).
3. The file is hashed (SHA-256) while it is stored, so it is read only once.
4. Duplicates: the same content in the same knowledge base is rejected with
   `409 {"code":"duplicate_document","document":{...}}`. A unique index on
   `(knowledge_base_id, content_hash)` makes this hold even for parallel
   uploads, and a per-user advisory lock keeps the limit checks exact.
   Uploading a failed or paused file again resumes that copy.

The same file in *another* of the user's knowledge bases is allowed: its
chunks and vectors are copied from a ready copy with the same embedding
model, with no parsing, LLM or embedding calls. The copy gets new chunk IDs and is independent: deleting
either document leaves the other intact. Because it reuses the stored chunks,
a copy keeps the chunking of the document it came from; after a splitter
change, delete the old copies to get the new chunking.

### The queue

The `documents` table is the queue; there is no separate broker.

```
 Upload ──▶ documents (status=pending)
                 │  ClaimNext: FOR UPDATE SKIP LOCKED, lease_token, locked_until
                 ▼
          ┌─────────────┐   lease renewed every lease/4 while working
          │  worker 1…N │──────────────────────────────────────────────┐
          └─────────────┘                                              │
   stage ''  ──▶ parse (stream to DocReader, save chunks as they come) │
   'parsed'  ──▶ enrich (LLM questions, 8 batches of 10 at once)       │
   'enriched'──▶ embed (1000 chunks a page; chunks.embedded marks done)│
   'embedded'──▶ summarize (section + document summaries; optional)     │
   'summarized'─▶ finalize (graph entities, resume profile) ──▶ ready  │
```

- **Leases.** A claim sets `locked_until` and a fresh `lease_token`. Every
  write a worker makes checks the token, so a worker that lost the document
  (deleted, paused, started over, or taken over) cannot overwrite the newer
  state; a worker that cannot renew for ¾ of the lease stops itself.
- **Stages.** Each finished stage is saved in `documents.stage`; a retry
  resumes after the last one. Within embedding, `chunks.embedded` marks each
  page whose vectors are stored, so only missing vectors are computed again.
- **Retries.** 429 and 5xx are retried inside the call first; errors that
  still fail a stage are retried by the queue (30 s, 60 s, up to 3 attempts),
  each resuming where the last stopped. Permanent ones fail at once:
  unsupported or empty file, rejected key, used-up quota, missing file.
- **Shutdown and crashes.** On shutdown, workers hand their document back
  (`pending`, attempt not counted). If the process dies, the lease expires and
  another worker takes the document over; a document that keeps crashing
  workers fails after 3 attempts.
- **Fairness.** `INGEST_MAX_PER_USER` caps how many of one user's documents
  are processed at once, so one large upload cannot hold every worker.

Document status lifecycle: `pending → processing → ready | failed`, with
`awaiting_key` (no embedding key yet) and `paused`. A message on a pending
document means it waits for a retry; on a ready one, that the summary failed.

### Pause, resume and start over

Every way to try again resumes; only Start over discards work.

| Action | API | Effect |
|---|---|---|
| Pause | `POST /documents/:id/pause` | stops the worker; stays paused across restarts |
| Resume / Retry | `POST /documents/:id/process` | continues from the saved stage |
| Summarize again | `POST /documents/:id/resummarize` | redoes only the summary |
| Start over | `POST /documents/:id/start-over` | discards everything and parses again |

Above `question_confirm_chunks` a document pauses before questions with a
cost estimate; Resume approves. A changed embedding model re-embeds the
document instead of mixing vectors.

### Where a stopped document resumes

Progress is saved per **stage**, and inside a stage per **batch of chunks**,
never as a position in the file or a page number. The file in storage is
never changed, so any stage can be redone from it.

| Stopped during | Saved so far | Resumes with |
|---|---|---|
| parse | nothing usable: a parse is only complete once DocReader's `total_chunks` is confirmed | the whole parse again, from byte 0 of the stored file; the chunks of the broken attempt are deleted first |
| enrich (questions) | questions of every answered chunk | the chunks that have no questions yet |
| embed | `chunks.embedded = true` for each stored page of 200 | the chunks with `embedded = false` |
| summarize | each finished section summary (`document_sections`) | the sections without a summary, then the document summary |
| finalize | — | finalize again; graph entities and the resume profile are deleted first, so nothing is duplicated |

A parse cannot resume mid-file, because DocReader extracts the whole text
before splitting it: a chunk's boundaries (and its overlap with the next)
depend on the text around it, and parsers such as MinerU and OCR read the
whole PDF. Parsing is usually the shorter part of the work; the LLM and
embedding calls that cost money and time come after it, and those resume
where they stopped.

Who restarts it: after a clean shutdown the document is already back in the
queue (`ReleaseIngest`) and the next start picks it up at once. After a
crash its lease (`locked_until`, 2 minutes) has to run out first. Either way
`ClaimNext` reads `stage` and the pipeline skips the finished stages.

### Document summaries (`summarize.go`)

With `knowledge_base.summarize_documents: true` (and a model available), the
stage after embedding writes a summary of each document, used by chat for
summaries, comparisons and choosing documents:

- **Short document** (≤ 16k chars of text): one call over the full text.
- **Long document**: `planSections` splits its chunks into at most 24
  sections of about 16k chars, starting a new one at a heading change once
  the current one is half full (the target grows for huge documents, so the
  cap holds). Each section is summarized as 3–6 bullets, 3 calls at a time,
  and saved at once; a section over 16k is sent as outline plus excerpts.
  The document summary (one sentence on what it is, then up to 8 bullets) is
  written from the section summaries. Cost: at most 25 calls per document.
- **Best effort.** A failed section is skipped and the document summary says
  how many parts it covers; any other failure is logged and the document
  still becomes ready (chat falls back to excerpts). Only a shutdown or a
  lost lease stops the stage, and the retry writes only the missing sections.
- A ready copy of the same file lends its summary and sections
  (`SummaryRepository.CopyFrom`) instead of new model calls.
- **Per-user switch.** Settings → Documents → "Summarize documents"
  (`summarize_documents` in the user's settings; on unless turned off). Off,
  the stage is skipped and summarize/compare questions use excerpts. The
  server-wide `knowledge_base.summarize_documents: false` turns it off for
  everyone.

### Model calls per document

Every model call made while a document is processed (generated questions,
summary, resume profile, graph entities) is counted: `runClaimed` puts a
counter on the context (`llm.WithCallCounter`), the traced client of
`llm.ResolveContext` adds one per `Chat`/`ChatStream`, and the attempt's
total is added to `documents.llm_calls` (migration 000012), failed attempts
included. Processing a document again from the start resets the count. The
document list shows it ("12 model calls"), and the log prints it per
attempt.

### Processing trace

`documents.ingest_trace` records each stage run (status, duration, model
calls, facts such as DocReader's parse stats). `GET /documents/:id/overview`
returns it with the summary and live chunk counts; chunks are paged with
`GET /documents/:id/chunks?offset&limit&q`.

Stored in `documents.summary` and `document_sections` (migration 000011);
deleted with the document's other derived data.

### Deleting documents and knowledge bases

`DocumentService.removeDocument` deletes one document:

1. Marks the row deleted (`documents.deleted_at`). From then on the queue
   skips it, a worker holding it loses its lease at its next write, and no
   upload copies from it.
2. Deletes its vectors (Qdrant, the current embedding collection), graph
   entities (Neo4j, when enabled), resume profile, summary sections and
   chunks (all hard deletes).
3. Deletes the stored file (disk or MinIO).

Running it again on a removed document is safe. Deleting a document
(`DELETE /documents/:id`) also lowers the knowledge base's `doc_count` if
the document was ready.

Deleting a knowledge base (`DELETE /knowledge-bases/:id`,
`DocumentService.DeleteKnowledgeBase`) hides the knowledge base first, so
no upload, search or chat reaches it, then removes every document in it,
in any status, the same way. It finishes even if the client disconnects.

At startup, `PurgeDeletedKnowledgeBases` removes whatever deleted knowledge
bases still hold: documents not yet removed (older deletes only hid the
knowledge base) and deleted documents with chunks left behind (a delete that
stopped halfway).

What stays: the rows of deleted documents and knowledge bases (soft
deletes), chat sessions and their messages, and vectors in other embedding
collections if the embedding model was changed since the document was
indexed.

Evaluation runs can be deleted once they have finished
(`DELETE /eval/jobs/:id`; 409 while queued or running).

---

## DocReader: Parsing & Chunking

The Go API never parses files itself. It streams the file to the Python
**DocReader** over gRPC (`docreader/server.py`, `ParseDocumentStream`):

```
Go ── header {file name, type, size, chunk settings} ──▶ DocReader
   ── data (1 MB pieces) … ─────────────────────────────▶
   ◀── ChunkBatch {100 chunks, each with its seq} … ─────
   ◀── ParseDone {total_chunks} ─────────────────────────
```

No message comes near gRPC's size limits, whatever the file size. Go checks
that chunk `seq` numbers are continuous and that it received `total_chunks`
chunks; otherwise the attempt fails and is retried, so a partial parse is
never indexed. DocReader reports errors as gRPC codes: `INVALID_ARGUMENT`
(unsupported type) and `FAILED_PRECONDITION` (no text) are permanent,
`DATA_LOSS` (upload size mismatch) and the rest are retried.

### Parser chain by file type

| Type | Primary parser | Fallback(s) |
|---|---|---|
| PDF | MinerU (GPU, optional) | `pymupdf4llm` → MarkItDown → RapidOCR (scanned) |
| DOCX | MarkItDown | `python-docx` |
| XLSX/CSV | MarkItDown | `openpyxl` / `csv` |
| Image | RapidOCR | — |
| TXT/Markdown | encoding-tolerant decode | — |

PDF fallbacks (`docreader/parsers/pdf_parser.py`): each text-layer parser
(`pymupdf4llm`, then MarkItDown) must return at least 100 characters to be
used; less, or an error, moves on to the next. OCR comes last because it is
the slowest: it renders every page as an image. If nothing reaches 100
characters, the longest partial result is used, and an empty one fails the
document as "no text".

PDF page workers: PDFs of 16+ pages are read by `PDF_PAGE_WORKERS`
processes in parallel (default min(4, CPUs)).

PDF page markers: `pymupdf4llm` and the OCR step work per page and insert
`<!-- PAGE n -->` markers, which the server uses to derive page provenance.
MarkItDown output has no markers, so its chunks carry no page number.

### Chunking (`docreader/splitter.py`)

```
Original document
        │
        ▼  blocks: paragraphs / list items (split at blank lines),
        │          heading lines, page markers,
        │          tables, code and math (never split, any size)
        ▼
┌─────────────────────────────────────────────┐
│            TextSplitter                     │
│  chunk_size    = 512 characters             │
│  chunk_overlap = 50 characters              │
│                                             │
│  • a chunk = whole blocks, up to chunk_size │
│  • every heading starts a new chunk         │
│  • only a paragraph > chunk_size is cut:    │
│    lines → sentences → clauses → words      │
│  • overlap: whole trailing pieces ≤ 50      │
│    chars, never across a heading            │
└─────────────────────────────────────────────┘
```

Why: the earlier splitter cut between any two words once a chunk reached 512
characters, so a list item ("Shift 1: 06:00 | to 14:00") or a rule could
straddle two chunks, and a new section often began at the tail of the
previous one. The chunk holding the answer then did not mention the topic,
which hurt the reranker (it scores each chunk on its own) and the answer
model. Now a chunk ends where a paragraph, list item or table ends;
headings, and the page markers before them, lead the content that follows.
Small sections give chunks under 512 characters; chat's merge & expand adds
their neighbours at query time.

PDF text is cleaned first (`parsers/pdf_cleanup.py`, using the page
markers): lines repeated at the top or bottom of many pages (running headers
such as "Acme | Manual | Rev 4") and page numbers there are removed, and a
table that continues on the next page under the same header row is joined
into one table. Reprocess documents to rechunk them.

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

How DocReader fills it (`server.py`, with `ProvenanceIndex` from `provenance.py`):

- `start` / `end` come from the splitter itself (`split_with_offsets`): each
  chunk is a run of consecutive units, so its start is its first unit's
  offset. They point into the normalized text (see Chunking), and
  `text[start:end]` is exactly the chunk, overlap included.
- `page` / `section`: every `<!-- PAGE n -->` marker and `# heading` is found
  **once** over the whole text; each chunk then takes, by binary search, the
  last marker and heading that start at or before its `start`. A chunk that
  begins with a heading gets that heading. Cost: O(text + chunks · log n), so
  5 MB of text takes about 1.5 s. (Earlier the text before every chunk was
  rescanned, which was quadratic: about 13 s for 1 MB, minutes for 5 MB; and
  offsets drifted with overlap, so later chunks got wrong pages.)

### Index-time generated questions (HyDE)

`document.go` → `enrichChunksWithQuestions` asks the LLM, in batches of 10
chunks, to generate 1–3 questions each chunk answers (`question_concurrency`
batches at once). The stage completes only when every chunk is answered; a
retry asks only for the missing ones. Those questions are:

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

`chunk_index` is assigned in the same order (0, 1, 2, … as chunks arrive
from DocReader), so a chunk's neighbours are also the rows with the same
`document_id` and a nearby `chunk_index`. Chat uses that form, because it can
load the neighbours of many hits in one query; following the links needs one
lookup per step. Migration `000010` adds the `(document_id, chunk_index)`
index for it.

---

## Embedding Process

`internal/service/embedding.go`:

| Provider | Model | Dimensions |
|---|---|---|
| OpenAI | `text-embedding-3-small` | 1536 |
| Ollama | `nomic-embed-text` | 768 (auto-detected at startup) |
| OpenAI-compatible | `EMBEDDING_MODEL` | `EMBEDDING_DIMENSIONS` |
| Gemini | `GEMINI_EMBEDDING_MODEL` (`gemini-embedding-2`) | `EMBEDDING_DIMENSIONS`, 128–3072 |

Provider selection: `EMBEDDING_PROVIDER` (`auto` or empty means OpenAI; set
`ollama` explicitly for Ollama). The deployment fixes the model and dimension;
the API key is the user's own (see [Keys](#keys)).

**Gemini** (`embedding_gemini.go`) calls the native `batchEmbedContents`
endpoint, at most 100 texts per call, with `EMBEDDING_DIMENSIONS` sent as
`outputDimensionality`. Gemini embeds a question and a passage differently:
`Embed` is only used for search queries and `BatchEmbed` only for chunks, so
queries are sent as `task: search result | query: …` and chunks as
`title: none | text: …` (`gemini-embedding-001` takes `taskType`
`RETRIEVAL_QUERY` / `RETRIEVAL_DOCUMENT` instead). If the user saved no
separate embedding key, their Gemini key from Model providers is used; the
Settings embeddings card says so.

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

`BatchEmbedWithPool` splits chunks into batches (`BATCH_EMBED_SIZE`, default 100)
and submits them to a goroutine pool (`CONCURRENCY_POOL_SIZE`, default 5).
Vectors are then upserted into Qdrant in groups of 40.

---

## Storage: PostgreSQL, Qdrant, Neo4j

### PostgreSQL (source of truth)

| Table | Purpose |
|---|---|
| `users` | accounts + bcrypt-hashed passwords |
| `knowledge_bases` | name, description, `type` (`general`/`resume`), doc count |
| `documents` | file metadata, content hash, status, error message, chunk count; ingest queue fields (stage, attempts, lease) |
| `chunks` | content, index, token count, metadata JSON, prev/next links, embedded flag |
| `sessions` / `messages` | chat history + references |
| `resume_profiles` | structured resume fields (LLM-extracted) |
| `user_settings` | per-user provider keys (AES-GCM) + defaults |
| `eval_jobs` | async evaluation jobs + reports |

Full-text: migration `000002` adds `search_vector tsvector`, a GIN index, and a
trigger that keeps it updated from `content`.

Migrations run at startup, each once (recorded in `app_migrations`).

### Qdrant (vectors)

```
Collection: kb_embeddings_1536   (or _768, depending on dimension)

Point {
  id:      <chunk uuid>
  vector:  [0.023, -0.156, ...]
  payload: {
    document_id:       "...",
    knowledge_base_id: "...",
    chunk_id:          "...",
    chunk_index:       2
  }
}
```

The payload holds IDs and filter fields only. Chunk text and metadata live
in Postgres alone: search asks Qdrant which chunks match, then loads the text
of the fused top results with one `ListSearchableByIDs` query. That query
also drops chunks whose document is deleted or not ready, so a stale vector
never surfaces old text. (Points written before this change still carry a
`content` key; it is ignored.)

Collections are namespaced by dimension only. Switching to a provider or model
with a *different* dimension creates a new collection; switching at the *same*
dimension (e.g. OpenAI 1536 → Gemini 1536) writes into the same collection,
where old and new vectors are not comparable. Either way, reprocess every
document after changing `EMBEDDING_PROVIDER` or the embedding model.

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
WITH q AS (
  SELECT CASE WHEN strpos(w::text, '!') > 0 THEN w            -- keep -exclude as typed
              ELSE replace(w::text, ' & ', ' | ')::tsquery END  -- any word may match
         || to_tsquery('english', $5) AS tsq                    -- plus joined pairs
  FROM websearch_to_tsquery('english', $1) AS w
)
SELECT ..., ts_rank(c.search_vector, q.tsq) AS rank
FROM q, chunks c JOIN documents d ON ...  -- ready, not deleted
WHERE c.search_vector @@ q.tsq
  AND c.knowledge_base_id = ANY($2)
  AND (cardinality($4::text[]) = 0 OR c.document_id = ANY($4))  -- plan scope
ORDER BY rank DESC
LIMIT $3
```

- `to_tsvector('english', content)` tokenizes, removes stopwords, and stems.
- `websearch_to_tsquery` alone ANDs every word, so "what are big table used
  for" only matched chunks containing *big*, *table* and *use*. The words are
  now OR'd (quoted phrases stay phrases; a query with `-exclude` is kept as
  typed), and `ts_rank` still ranks chunks with more of the words first.
- `keywordCompounds` adds adjacent word pairs joined (`big table` →
  `bigtable`, up to 8, skipping stopwords), so a question that splits a
  compound name still finds it.
- `ts_rank` scores matches (higher for more matched terms and close proximity).
- `normalizeKeywordScores` maps ranks to 0..1 using 5th/95th percentile bounds
  so outlier scores don't squash the distribution.

**Typos and partial words (`pg_trgm`, migration 000013).** Full-text search
only matches whole (stemmed) words, so "bigtabel" or "kestr" find nothing.
`FuzzySearch` runs next to it:

1. `fuzzyTerms` takes the query's words of 4+ letters that aren't fillers
   (at most 6), and `ChunkUnknownTerms` keeps those that no searchable chunk
   of the knowledge bases contains. Usually there are none, and nothing more
   runs.
2. Each unknown word is matched by trigram word similarity
   (`content %> word`, default threshold 0.6) on the GIN index
   `idx_chunks_content_trgm`. At most 300 matches are scored
   (`word_similarity`), and the best `topK` become their own list in the
   fusion (`MatchType: "fuzzy"`), next to vector, keyword and graph.

On 100k chunks: about 10 ms for a word in a few chunks; 0.24 s in the worst
case, a word similar to one in nearly every chunk (7.8 s before the 300
cap). On that test data the index was 20 MB next to a 172 MB table; varied real text gives a larger index.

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

`internal/service/rerank.go` runs after retrieval when
`retrieval.enable_rerank` is true. **It is off by default**: on the
Kestrel/Orion golden set (107 questions, 29 of them vague) the cross-encoder
changed the result for 21 questions, 10 for the better and 11 for the worse
(MRR 0.845 → 0.840, Hit@5 98 → 98), at about 2 s per question on CPU. The
remaining misses are vocabulary gaps that search never retrieves, which a
reranker cannot fix. With it off, chat goes straight from search to merge &
expand and the context budget.

The dev stack doesn't start the service any more (`profiles: [reranker, full]`
in `docker-compose.dev.yml`); `make dev-infra-reranker` starts it. The
retrieval eval (`/eval`) still reports a "Reranked" column whenever the service
answers on `RERANKER_URL`, so it can be re-measured on new data at no model
cost. The eval reranks with the cross-encoder only: it checks `/health` first,
and if the service is down it reports search metrics alone instead of falling
back to the LLM reranker (one paid call per question).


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
Load history → Plan ─┬─ lookup ──── HybridSearch (in scope) → Add history refs → Rerank
                     │                → Merge/expand → Filter top-K → Small docs whole
                     ├─ summarize ─┐
                     ├─ compare ───┴─ Gather documents (equal share each)
                     └─ clarify ──── Reply with a question (no retrieval, no model call)
     → Format context (+ task note) → Stream answer (SSE) → Save messages
```

### Planner

Not every question is a search for passages. "Summarize the doc" needs whole
documents (and, with several, which one?); "what do these 2 docs suggest?"
needs each of two documents, not a global top 5 that may all come from one.
Instead of a code path per wording, one model call (`planner.go`) decides
*what* is asked, and a few fixed operations decide *how* to fetch it:

| Operation | Context |
|---|---|
| `lookup` | Today's search, optionally limited to documents (`HybridSearchInDocs`: vector, keyword, graph and expansion all honour the scope) |
| `summarize` | Each document whole if it fits its share of 24k chars; otherwise its stored summary and section summaries, or (without them) its outline plus excerpts spread across it |
| `compare` | As `summarize`, with an equal share per document (up to 4), plus the passages of each that best match the question |
| `clarify` | None. The reply asks which document is meant, names the likeliest, and offers them as follow-up buttons |

The planner sees the question, the conversation, and a **catalog** of the
KBs' ready documents with short ids and, when summarized, the first sentence
of their summary (`D1: Kafka.pdf (selected) — Kafka operations handbook.`,
`D2: Redis.md (cited)`), so "the doc about retention" resolves even when no
title says so: *selected* are the `document_ids` the client sent
with the question; *cited* are the documents of the previous answer's
references, which is what "these" or "it" usually means. It replies with JSON:

```json
{"operation": "compare", "documents": ["D1", "D2"], "query": "What do Kafka.pdf and Redis.md suggest?", "clarify": "", "options": []}
```

`resolvePlan` then applies the rules, so a wrong reply cannot widen the scope:
ids are matched to the catalog (unknown ones dropped); a selection is a hard
limit; an operation without documents takes the implied ones (those the
question names by title, the only document, the single cited one, the cited
ones, or a small KB's documents) or becomes `clarify`; an unknown operation
is `lookup`. A lookup without ids is limited to documents whose full title
(with extension) is in the question; bare names like "notes" never narrow it.

The chat UI selects whole knowledge bases, not documents, so a clarifying
reply ends with a `:::followups` block, the same one the answer model writes,
which the UI shows as buttons: "Summarize Kafka.pdf" for a summary,
"Compare Kafka.pdf and Redis.md" (pairs of the three likeliest) for a
comparison, or the planner's own `options` when it chose to clarify. Clicking
one sends a question that names the document, and the title rule above makes
it land even if the planner names no id.

Cost: the planner replaces the rewrite call for follow-ups, so they make no
extra call. A first question only calls it when its wording may need more
than a lookup (`needsPlanning`: summary, overview, compare, "this document",
"these", …); otherwise it is a lookup at once, as before. If the planner
fails or replies with something unreadable, the question is a lookup (with
the old rewrite). `conversation.enable_planner: false` turns it off.

For a long document with a stored summary, the context is that summary, the
passages that best match the question (for a comparison), then the section
summaries in order, as many as fit its share. Without one, it is an outline
plus excerpts; the task note tells the answer model which it was given, so it
says when a summary is based on excerpts. Excerpts are picked with `spreadOrder` (0, n/2, n/4, 3n/4,
…) after the section openings, so any budget covers the whole document rather
than its first pages.

### Streamed events

The request body is `{query, knowledge_base_ids, document_ids?, provider?, model?}`.
`document_ids` (optional) limits the chat to those documents; each must belong
to the user and to one of the given KBs (else 404), and with no KBs given the
documents' own are used.

`POST /api/v1/chat/:session_id` streams Server-Sent Events. Each event is
`{"type": ..., "data": ...}`:

| Type | Data | When |
|---|---|---|
| `thinking` | `{content}` — a stage label | "Understanding your question", "Searching your knowledge base", "Reading Kafka.pdf", "Comparing A, B", "Ranking N passages", "Writing the answer" |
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

1. If a hit is short (< 350 chars), add the chunks up to 2 positions before
   and after it in its document and join them with `concatNoOverlap` (removes
   overlapping suffix/prefix), capped at 850 chars. One query
   (`ListWindows`) loads the windows of all short hits together:

   ```sql
   SELECT c.* FROM chunks c
   WHERE c.id IN (
     SELECT n.id FROM chunks h
     JOIN chunks n ON n.document_id = h.document_id
      AND n.chunk_index BETWEEN h.chunk_index - 2 AND h.chunk_index + 2
     WHERE h.id = ANY($1))          -- the short hits
   ORDER BY c.document_id, c.chunk_index;
   ```

   Each hit is one primary-key lookup plus one range scan on
   `idx_chunks_doc_chunk_index`; 20 hits in a 200k-chunk table take about
   2 ms. The previous version walked `prev_chunk_id`/`next_chunk_id` one
   lookup at a time, up to 5 sequential queries per short hit.
2. Merge adjacent chunks from the same document when their indexes are
   consecutive.

After merging, `filterTopK` keeps the best `rerank_top_k` (16) results and
then `withinBudget` drops the lowest-ranked ones past
`context_budget_chars` (20,000 chars, about 5k tokens; the first result is
always kept). With ~330-char chunks merged up to 850 chars, 16 passages
reach the budget only when most are merged. Answers are generated at `answer_temperature` (0.2), so they
stay close to the sources.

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

Providers: OpenAI, Anthropic Claude, Google Gemini, DeepSeek, Ollama.

**Gemini chat** (`internal/service/llm/gemini.go`) uses the native API
(`models/{model}:generateContent`, streaming via
`:streamGenerateContent?alt=sse`), with the key in the `x-goog-api-key`
header, never the URL. System messages become `systemInstruction`, the
assistant role becomes `model`, and consecutive same-role messages are joined.
Thinking tokens count against `maxOutputTokens`, so the client never sends a
budget below 2,048; thought parts are dropped from the answer. A blocked
prompt or an empty answer is an error, not a blank reply. Google answers an
invalid key with 400 `API_KEY_INVALID`; that and 401/403 count as a rejected
key. Default model: `GEMINI_CHAT_MODEL` (`gemini-3.5-flash-lite`). In the
fallback order Gemini comes after Claude.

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

### Chat evals (`make chat-eval`)

`cmd/chateval` scores the planner and the answers on fixed, made-up documents
(`internal/evaldata/planner.json`, `answers.json`). It reads no stored data
and calls only the model (`$OPENAI_API_KEY`, `-model`, default `CHAT_MODEL`),
so runs are comparable.

- **Planner** (30 questions, ~24 model calls; first questions without a
  document-level cue are lookups with no call). Each case runs the real
  `planQuestion` (gate, catalog with summary gists, model call,
  `resolvePlan`) over a 6-document catalog, with optional history and
  selection, and checks the operation and the exact documents. A clarifying
  reply must offer follow-ups.
- **Answers** (12 questions, 24 calls). Each case runs `formatContext` and
  `streamGenerate` (configured prompts, task notes, temperature) over its
  sources. Citations are checked in code: every `[n]` must be a real source,
  required ones must be cited, an answerable case must cite something. A judge
  model (`-judge-model`, default the same) grades which required facts are
  stated, lists unsupported statements, and whether the answer says the
  sources lack the answer (scored on unanswerable cases).

```text
planner:  operation right · documents right · both
answers:  fact recall · all facts · faithful · citations right · declines right
```

The judge is a model grading a model: read its `unsupported` list before
acting on a number. Statements that only say the sources lack something are
never counted (small judges list them despite the prompt).

### Async jobs

- `POST /api/v1/eval/jobs` — start a job (returns `pending` immediately).
- `GET /api/v1/eval/jobs` — list recent jobs.
- `GET /api/v1/eval/jobs/:id` — fetch a job.

Jobs run in a goroutine and transition `pending → processing → completed |
failed`, persisting the report in `eval_jobs`. The UI polls every 6 seconds.
The CLI remains available via `go run ./cmd/eval`.

Each job also saves what it ran on, at creation (migration 000014):
`dataset_name` (the uploaded file's name, sent as `dataset_name` in the create
request, or "Built-in golden set"), `query_count`, and `kb_names`, the
`{id, name}` of every knowledge base the run searches (each question's own
ids, else the dataset default, else the selected or all of the user's
knowledge bases). The names are a snapshot, so a run still says what it
searched after a knowledge base is renamed or deleted; the Evaluations page
shows the file and the knowledge bases in the run list and the run header, and
strikes through deleted ones. Runs created before this show no file name.

---

## Load Testing DocReader

`cmd/loadtest` streams files to DocReader with the client the server uses
(`ParseStream`), at several concurrency levels, and reports throughput and
latency per level:

```bash
make loadtest ARGS="-gen-mb 2 -c 1,2,4"            # generated 2 MB markdown
make loadtest ARGS="-file samples/,big.pdf -n 20"  # your files, taken in turn
```

```
 conc    ok   err  docs/min    MB/s      p50      p95      p99      max  chunks/doc
    1     8     0     122.8    4.09    482ms    513ms    513ms    513ms        4317
    2     8     0      83.5    2.78    1.38s    1.52s    1.52s    1.52s        4317
    4    16     0      67.8    2.26    3.66s    3.98s     4.1s     4.1s        4317
```

Flags: `-addr` (default `$DOCREADER_ADDR`), `-c` levels, `-n` parses per
level, `-timeout`, `-chunk-size`, `-overlap`, `-warmup` (one untimed parse
first, so OCR model loading is not measured). Failures are counted by gRPC
code under each row. Run `docker stats` alongside for CPU and memory.

Reading the results (the run above is one local DocReader process):

- **Throughput falls as concurrency rises.** Parsing is CPU-bound Python, so
  the GIL lets one parse run at a time; more parallel parses only contend.
  Scale by running more DocReader processes or containers, not more
  requests per process, and keep `INGEST_WORKERS` near what one process
  sustains times the number of processes.
- **Memory grows with concurrency:** each parse holds its file, the text and
  all chunks.
- **A timed-out parse keeps running in DocReader**, slowing later requests;
  restart DocReader between runs that hit timeouts.

---

## Configuration Reference

| Parameter | Description | Default |
|---|---|---|
| `chunk_size` | characters per chunk | 512 |
| `chunk_overlap` | overlapping characters | 50 |
| `embedding_top_k` | retrieval candidates fed to rerank | 20 |
| `rerank_top_k` | passages kept for the answer (after rerank/MMR when on) | 16 |
| `vector_threshold` | minimum cosine similarity | 0.3 |
| `rerank_threshold` | minimum composite score (LLM path) | 0.5 |
| `max_rounds` | conversation history turns | 5 |
| `enable_rewrite` | LLM query rewrite | true |
| `enable_rerank` | rerank chat results (cross-encoder, LLM fallback) | false |
| `enable_query_expansion` | local query expansion | true |
| `enable_planner` | plan each question: lookup, summarize, compare or clarify | true |
| `answer_temperature` | sampling temperature of the answer | 0.2 |
| `context_budget_chars` | max characters of lookup context (0 = no cap) | 20000 |
| `summarize_documents` | write section and document summaries at ingest (≤ 25 model calls per document); users can also turn it off for themselves | true |
| `BATCH_EMBED_SIZE` | embeddings per batch | 100 |
| `CONCURRENCY_POOL_SIZE` | embedding goroutine pool | 5 |
| `RERANKER_URL` | cross-encoder endpoint | empty = LLM fallback |
| `MAX_DOCS_PER_KB` | documents per knowledge base (0 = no limit) | 100 |
| `MAX_STORAGE_MB_PER_USER` | total file size per user (0 = no limit) | 2048 |
| `INGEST_WORKERS` | documents processed at once | 2 |
| `INGEST_MAX_PER_USER` | one user's documents processed at once (0 = no cap) | 2 |
| `question_concurrency` | question batches generated at once per document | 8 |
| `question_confirm_chunks` | pause before questions above this many chunks (0 = off) | 2000 |
| `PDF_PAGE_WORKERS` | DocReader processes reading one PDF's pages | min(4, CPUs) |
| `DOCREADER_TIMEOUT_MINUTES` | max time for parsing one document | 30 |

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
