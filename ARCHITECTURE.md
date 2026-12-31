# Architecture

How Knowledge Base turns files into cited answers.

**How to read this:**
- **[Part 1: The big picture](#part-1-the-big-picture)** takes about five minutes. Read it first.
- **[Part 2: How each part works](#part-2-how-each-part-works)** has one section per component. Each starts with a short summary and key points; the full detail (SQL, formulas, edge cases, numbers) is folded under **Details**.
- **[Part 3: Reference](#part-3-reference)** lists the API, configuration and design decisions.

---

## Part 1: The big picture

### What it does

1. **Indexes documents.** You upload PDFs, Word, Excel, CSV, Markdown, text or images. Each file is parsed, split into small passages (*chunks*), and turned into vectors (*embeddings*).
2. **Answers questions.** A question is matched against the chunks by meaning and by keywords. The best passages go to a language model, which answers and cites them.
3. **Writes research reports.** Deep research turns one question into a long, cited report from the web, your documents, or both.

### The components

```
               ┌──────────────────────────────┐
               │      Browser (Vue 3 app)      │
               │ Documents · Chat · Research   │
               │ Eval · Settings               │
               └──────────────┬───────────────┘
                              │ REST + streaming (SSE)
                              ▼
               ┌──────────────────────────────┐        ┌──────────────────┐
               │     Go API server (Gin)       │──gRPC─▶│  DocReader       │
               │  handlers → services → repos  │        │  Python: parse + │
               │  + background ingest workers  │        │  chunk files     │
               └──┬─────────┬─────────┬───────┘        └──────────────────┘
                  │         │         │      │
                  ▼         ▼         ▼      └────────▶ model providers
          ┌──────────┐ ┌────────┐ ┌──────────┐          (OpenAI, Claude, Gemini,
          │ Postgres │ │ Qdrant │ │ MinIO or │           DeepSeek, Ollama)
          │ text,    │ │ vectors│ │ disk:    │
          │ metadata,│ │        │ │ uploaded │          optional: Neo4j graph,
          │ queue    │ │        │ │ files    │          cross-encoder reranker
          └──────────┘ └────────┘ └──────────┘
```

| Component | Job | Code |
|---|---|---|
| **Frontend** | The web app | `frontend/src` |
| **API server** | REST API, chat pipeline, background ingestion | `cmd/server`, `internal/` |
| **DocReader** | Turns a file into text and chunks | `docreader/` |
| **Postgres** | Source of truth: users, documents, chunk text, chat history, settings, eval runs. Also the ingest queue and keyword search | `migrations/` |
| **Qdrant** | Vectors only, for search by meaning | `internal/vectorstore/qdrant.go` |
| **MinIO or local disk** | The uploaded files | `internal/storage` |
| **Model providers** | Chat models and embeddings, each user with their own keys | `internal/service/llm` |
| **Neo4j** (optional) | Knowledge graph of entities | `internal/vectorstore/neo4j.go` |
| **Reranker** (optional, off by default) | Cross-encoder that re-scores passages | `reranker/` |

### Flow 1: adding a document

```
upload ─▶ checks (type, size, limits, duplicate?) ─▶ file stored, document queued
                                                          │
             background worker ◀──────────────────────────┘
               1. parse      DocReader extracts text and splits it into chunks
               2. enrich     a model writes questions each chunk answers (optional)
               3. embed      chunks become vectors in Qdrant
               4. summarize  section and document summaries (optional)
               5. finalize   graph entities, resume profile ─▶ ready
```

Progress is saved after every step, so a document survives restarts and crashes. Upload returns at once; the document list shows each step.

### Flow 2: answering a question

```
question ─▶ planner: what kind of question is it?
               │
   lookup ─────┼─▶ hybrid search: vectors + keywords + names + typo match (+ graph)
               │       ─▶ fuse the lists (RRF) ─▶ add neighbouring chunks ─▶ fit the budget
               │       ─▶ note what the sources have on the question, and what not
               │       ─▶ the model can search again for a fact that is missing
   summarize / ┼─▶ stored document summaries (or excerpts)
   compare     │
   which one? ─┼─▶ reply "Which document do you mean?" with buttons
   about the   │
   chat ───────┼─▶ the last answer, no search
   unclear ────┴─▶ reply "I didn't understand that"
               ▼
       model writes the answer with [n] citations, streamed to the browser
```

### Code map

| Path | What's there |
|---|---|
| `cmd/server` | The API server's `main` |
| `cmd/eval`, `cmd/chateval`, `cmd/evalgate` | Retrieval eval, chat eval, CI eval gate |
| `cmd/loadtest` | DocReader load test |
| `internal/handler`, `internal/router` | HTTP endpoints |
| `internal/service` | The logic: `document.go` + `ingest.go` (ingestion), `search.go`, `chat*.go` + `planner.go`, `rerank.go`, `embedding*.go`, `summarize.go`, `settings.go`, `eval.go` |
| `internal/service/llm` | One client per model provider |
| `internal/service/deepresearch` | Deep research pipeline |
| `internal/repository` | Postgres queries (`queries.go`) |
| `internal/vectorstore`, `internal/storage` | Qdrant, Neo4j, file storage |
| `internal/evaldata` | Golden question sets and the gate corpus |
| `migrations/` | Database schema, applied at startup |
| `docreader/` | Python parser service (`server.py`, `splitter.py`, `parsers/`) |
| `frontend/` | Vue app |

### Glossary

| Term | Meaning |
|---|---|
| **Knowledge base (KB)** | A named collection of documents. Chat searches the KBs you select |
| **Chunk** | A passage of a document, about 512 characters, the unit that is searched and cited |
| **Embedding** | A list of numbers that represents a text's meaning; similar texts get similar vectors |
| **Hybrid search** | Vector search and keyword search run together |
| **RRF** | Reciprocal Rank Fusion: merges several ranked lists by rank, not raw score |
| **Planner** | One model call that decides what kind of question it is |
| **Stage** | A finished ingestion step, saved so work resumes there |
| **Lease** | A worker's time-limited claim on a document |
| **Golden set** | Questions with known evidence, used to score search |

---

## Part 2: How each part works

### 1. Ingestion

**In short:** upload is quick and asynchronous. The `documents` table doubles as the job queue, and background workers move each document through five stages, saving progress after each.

- Uploads are checked for type, size, per-user limits and duplicates before anything is stored.
- The same file in **another** of your knowledge bases is copied instantly from the ready copy: no parsing, model or embedding calls.
- Workers claim documents with a lease, so a crashed or stopped worker never leaves a document stuck or half-written.
- Status: `pending → processing → ready | failed`, plus `awaiting_key` when no embedding key was saved yet.

<details>
<summary><b>Details: upload checks and duplicates</b></summary>

`DocumentService.Upload`:

1. Owner, file type and size (`MAX_FILE_SIZE_MB`).
2. Limits: at most `MAX_DOCS_PER_KB` documents in one knowledge base and `MAX_STORAGE_MB_PER_USER` of files per user (0 turns a limit off).
3. The file is hashed (SHA-256) while it is stored, so it is read only once.
4. Duplicates: the same content in the same knowledge base is rejected with `409 {"code":"duplicate_document","document":{...}}`. A unique index on `(knowledge_base_id, content_hash)` makes this hold even for parallel uploads, and a per-user advisory lock keeps the limit checks exact. A failed earlier copy of the file is replaced instead of blocking the upload.

A copy into another knowledge base gets new chunk IDs and is independent: deleting either document leaves the other intact. Chunks are only copied when the current splitter version cut them; otherwise the file is processed normally.

</details>

<details>
<summary><b>Details: the queue, leases and retries</b></summary>

```
 Upload ──▶ documents (status=pending)
                 │  ClaimNext: FOR UPDATE SKIP LOCKED, lease_token, locked_until
                 ▼
          ┌─────────────┐   lease renewed every lease/4 while working
          │  worker 1…N │
          └─────────────┘
   stage ''     ──▶ parse     (stream to DocReader, save chunks as they come)
   'parsed'     ──▶ enrich    (model questions, saved per batch of 10)
   'enriched'   ──▶ embed     (200 chunks a page; chunks.embedded marks done)
   'embedded'   ──▶ summarize (section + document summaries; optional)
   'summarized' ──▶ finalize  (graph entities, resume profile) ──▶ ready
```

- **Leases.** A claim sets `locked_until` (2 minutes) and a fresh `lease_token`. Every write a worker makes checks the token, so a worker that lost the document (deleted, restarted by the user, or taken over after its lease ran out) cannot overwrite the newer state.
- **Retries.** Transient errors (DocReader unavailable, provider 5xx, a stream that ends early) are retried with backoff (30 s, 60 s), up to 3 attempts. Permanent ones fail at once: unsupported or empty file, rejected embedding key, missing file.
- **Shutdown and crashes.** On shutdown, workers hand their document back (`pending`, attempt not counted). If the process dies, the lease expires and another worker takes over; a document that keeps crashing workers fails after 3 attempts.
- **Fairness.** `INGEST_MAX_PER_USER` caps how many of one user's documents are processed at once, so one large upload cannot hold every worker.
- A pending document with an error message is waiting for a retry.

</details>

<details>
<summary><b>Details: where a stopped document resumes</b></summary>

Progress is saved per **stage**, and inside a stage per **batch of chunks**, never as a position in the file. The stored file never changes, so any stage can be redone from it.

| Stopped during | Saved so far | Resumes with |
|---|---|---|
| parse | nothing usable: a parse is complete only once DocReader's `total_chunks` is confirmed | the whole parse again; the broken attempt's chunks are deleted first |
| enrich | questions of each finished batch of 10 chunks | the chunks without questions |
| embed | `chunks.embedded = true` for each stored page of 200 | the chunks with `embedded = false` |
| summarize | each finished section summary (`document_sections`) | the missing sections, then the document summary |
| finalize | nothing | finalize again; graph entities and the resume profile are deleted first, so nothing is duplicated |

A parse can't resume mid-file: DocReader extracts the whole text before splitting it, chunk boundaries depend on the surrounding text, and parsers such as MinerU and OCR read the whole PDF. Parsing is usually the shorter part; the paid model and embedding calls come after it, and those resume where they stopped.

After a clean shutdown the document is back in the queue at once (`ReleaseIngest`). After a crash its lease has to run out first. Either way `ClaimNext` reads `stage` and the pipeline skips finished stages.

</details>

<details>
<summary><b>Details: document summaries</b></summary>

`summarize.go`. With `knowledge_base.summarize_documents: true` and a model available, the stage after embedding writes a summary of each document, used by chat for summaries, comparisons and choosing documents:

- **Short document** (≤ 16k characters): one call over the full text.
- **Long document:** `planSections` splits its chunks into at most 24 sections of about 16k characters, starting a new one at a heading change once the current one is half full (the target grows for huge documents, so the cap holds). Each section is summarized as 3–6 bullets, 3 calls at a time, and saved at once; a section over 16k is sent as outline plus excerpts. The document summary (one sentence on what it is, then up to 8 bullets) is written from the section summaries. At most 25 calls per document.
- **Best effort.** A failed section is skipped and the summary says how many parts it covers; any other failure is logged and the document still becomes ready (chat falls back to excerpts). Only a shutdown or a lost lease stops the stage, and the retry writes only the missing sections.
- A ready copy of the same file lends its summary and sections (`SummaryRepository.CopyFrom`).
- **Per-user switch:** Settings → Documents → "Summarize documents". Off, the stage is skipped and summary questions use excerpts. The server-wide `knowledge_base.summarize_documents: false` turns it off for everyone.

Stored in `documents.summary` and `document_sections` (migration 000011).

</details>

<details>
<summary><b>Details: counting model calls</b></summary>

Every model call made while a document is processed (generated questions, summary, resume profile, graph entities) is counted: `runClaimed` puts a counter on the context (`llm.WithCallCounter`), the traced client of `llm.ResolveContext` adds one per `Chat`/`ChatStream`, and the attempt's total is added to `documents.llm_calls` (migration 000012), failed attempts included. Processing a document again from the start resets the count. The document list shows it ("12 model calls").

</details>

<details>
<summary><b>Details: deleting documents and knowledge bases</b></summary>

`DocumentService.removeDocument` deletes one document:

1. Marks the row deleted (`documents.deleted_at`). From then on the queue skips it, a worker holding it loses its lease at its next write, and no upload copies from it.
2. Deletes its vectors (current embedding collection), graph entities, resume profile, summary sections and chunks (hard deletes).
3. Deletes the stored file.

It is safe to run twice. Deleting a ready document also lowers the knowledge base's `doc_count`.

Deleting a knowledge base hides it first, so no upload, search or chat reaches it, then removes every document in it the same way. It finishes even if the client disconnects. At startup, `PurgeDeletedKnowledgeBases` cleans up whatever deleted knowledge bases still hold (older deletes, or a delete that stopped halfway).

What stays: the rows of deleted documents and knowledge bases (soft deletes), chat sessions and messages, and vectors in other embedding collections if the embedding model was changed since indexing. Finished eval runs can be deleted (`DELETE /eval/jobs/:id`; 409 while running).

</details>

---

### 2. DocReader: parsing and chunking

**In short:** the Go server never parses files. It streams each file to the Python DocReader over gRPC and gets chunks back in batches.

- Each file type has a chain of parsers; if one fails or finds almost no text, the next is tried, and OCR handles scanned pages.
- Chunks follow the document's structure: a chunk is made of whole paragraphs, list items or table rows, a heading starts a new chunk, and very short sections are joined.
- Each chunk carries its page, section and exact position in the text.

<details>
<summary><b>Details: the streaming protocol</b></summary>

`docreader/server.py`, `ParseDocumentStream`:

```
Go ── header {file name, type, size, chunk settings} ──▶ DocReader
   ── data (1 MB pieces) … ─────────────────────────────▶
   ◀── ChunkBatch {100 chunks, each with its seq} … ─────
   ◀── ParseDone {total_chunks} ─────────────────────────
```

No message comes near gRPC's size limits, whatever the file size. Go checks that chunk `seq` numbers are continuous and that it received `total_chunks` chunks; otherwise the attempt fails and is retried, so a partial parse is never indexed. Errors are gRPC codes: `INVALID_ARGUMENT` (unsupported type) and `FAILED_PRECONDITION` (no text) are permanent; `DATA_LOSS` (upload size mismatch) and the rest are retried.

</details>

<details>
<summary><b>Details: parsers by file type</b></summary>

| Type | First choice | Fallbacks |
|---|---|---|
| PDF | MinerU (GPU, optional) | `pymupdf4llm` → MarkItDown → RapidOCR (scanned) |
| DOCX | MarkItDown | `python-docx` |
| XLSX / XLS / CSV | cells read with `pandas` or `csv`, written as tables (`sheets.py`) | none |
| Image | RapidOCR | none |
| TXT / Markdown | encoding-tolerant decode (`text_files.py`, also used for CSV) | none |

For PDFs (`parsers/pdf_parser.py`), each text-layer parser must return at least 100 characters to be used; less, or an error, moves to the next. OCR comes last because it is slowest: it renders every page as an image. If nothing reaches 100 characters, the longest partial result is used, and an empty one fails the document as "no text".

`pymupdf4llm` and OCR work per page and insert `<!-- PAGE n -->` markers, used for page numbers. MarkItDown output has no markers, so its chunks carry no page number.

PDF text is cleaned first (`parsers/pdf_cleanup.py`): lines repeated at the top or bottom of many pages (running headers such as "Acme | Manual | Rev 4") and page numbers there are removed, and a table that continues on the next page under the same header row is joined into one. Pictures embedded in the text itself (`data:` URIs) are replaced by their description for every file type (`cleanup.py`).

</details>

<details>
<summary><b>Details: how text is split into chunks</b></summary>

`docreader/splitter.py`:

```
text ─▶ blocks: paragraphs and list items (split at blank lines), heading lines,
        page markers, tables, code and math
     ─▶ chunks of whole blocks, up to chunk_size (512 characters)
          • every heading starts a new chunk
          • a longer paragraph is cut: lines → sentences → clauses → words
          • a longer table is cut between rows; each part repeats the header
          • code and math stay whole up to 2,000 characters, the most a chunk can have
          • overlap: whole trailing pieces up to 50 characters, never across a heading
     ─▶ a section under 150 characters is joined with its first sub-section, or with
        a section next to it at the same level
```

Why: the earlier splitter cut between any two words once a chunk reached 512 characters, so a list item ("Shift 1: 06:00 | to 14:00") could straddle two chunks and a new section often began at the tail of the previous one. The chunk holding the answer then didn't mention the topic, which hurt the reranker and the answer model. Chat adds the neighbours of short chunks at query time.

The splitter trims the text and collapses 3+ newlines into one blank line. It does **not** lowercase or strip punctuation, which carry meaning for embeddings. Reprocess documents to rechunk them.

</details>

<details>
<summary><b>Details: chunk metadata (page, section, offsets)</b></summary>

```json
{ "page": 2, "section": "Kafka at Acme", "section_path": "Work Experience > Kafka at Acme", "start": 1842, "end": 2356,
  "questions": ["What was Kafka built to solve?"] }
```

- `start` / `end` come from the splitter (`split_with_offsets`): `text[start:end]` is exactly the chunk, overlap included, in the normalized text. `header_chars` is the length of a table header repeated in front of it.
- `page` / `section`: `ProvenanceIndex` (`provenance.py`) finds every page marker and heading **once**, then each chunk takes, by binary search, the last marker and heading at or before its `start`. A chunk that begins with a page marker or heading belongs to it; one with several sections belongs to the section above them all. `section_path` adds the headings above (closest three levels), when there are any. 5 MB of text takes about 1.5 s (the old per-chunk rescan was quadratic: minutes for 5 MB, with pages drifting under overlap).
- `questions` are added later by the Go service (see Enrichment).

</details>

---

### 3. Enrichment and embeddings

**In short:** before a chunk is turned into a vector, it gets context: its document title, section, and questions a model generated for it. The stored text stays unchanged; only the embedding input is enriched.

- **Generated questions** (optional, needs a model) make a chunk's vector closer to how people actually ask.
- **Linked chunks:** each chunk knows its neighbours, so chat can add surrounding text to a short hit.
- **Providers:** OpenAI, Gemini, Ollama, or any OpenAI-compatible endpoint. The server picks the model; each user brings their own key.

| Provider | Model | Dimensions |
|---|---|---|
| OpenAI | `text-embedding-3-small` | 1536 |
| Ollama | `nomic-embed-text` | 768 (detected at startup) |
| OpenAI-compatible | `EMBEDDING_MODEL` | `EMBEDDING_DIMENSIONS` |
| Gemini | `GEMINI_EMBEDDING_MODEL` (`gemini-embedding-2`) | `EMBEDDING_DIMENSIONS`, 128–3072 |

`EMBEDDING_PROVIDER` selects the provider (`auto` or empty means OpenAI; set `ollama` explicitly for Ollama).

<details>
<summary><b>Details: generated questions, embedding text and batching</b></summary>

**Generated questions.** `enrichChunksWithQuestions` asks the model, in batches of 10 chunks, for 1–3 questions each chunk answers. They are added to the embedding input and to the rerank passage. Without a model this step is skipped.

**Embedding input** (`buildEmbeddingText`):

```text
Document: Kafka.pdf
Section: Kafka > Design Goals
Questions:
- What was Kafka built to solve?
<chunk content>
```

**Linked chunks.** Migration 000005 adds `prev_chunk_id` / `next_chunk_id`. `chunk_index` follows the same order (0, 1, 2…), so a chunk's neighbours are also the rows with the same `document_id` and nearby `chunk_index`. Chat uses that form because it loads the neighbours of many hits in one query; migration 000010 adds the `(document_id, chunk_index)` index for it.

**Batching.** `BatchEmbedWithPool` splits chunks into batches (`BATCH_EMBED_SIZE`, default 5) on a goroutine pool (`CONCURRENCY_POOL_SIZE`, default 5). Vectors are upserted into Qdrant in groups of 40.

**Gemini** (`embedding_gemini.go`) uses the native `batchEmbedContents` endpoint, at most 100 texts per call, with `EMBEDDING_DIMENSIONS` sent as `outputDimensionality`. Queries are sent as `task: search result | query: …` and chunks as `title: none | text: …` (`gemini-embedding-001` uses `taskType` `RETRIEVAL_QUERY` / `RETRIEVAL_DOCUMENT` instead). Without a separate embedding key, the user's Gemini key from Model providers is used.

</details>

---

### 4. Storage

**In short:** Postgres holds everything that matters, including all chunk text. Qdrant holds only vectors and the IDs needed to filter them. Files sit in MinIO or on disk.

| Postgres table | Holds |
|---|---|
| `users` | Accounts, bcrypt-hashed passwords |
| `knowledge_bases` | Name, description, type (`general` / `resume`), document count |
| `documents` | File metadata, content hash, status, summary, model-call count; queue fields (stage, attempts, lease) |
| `document_sections` | Section summaries of long documents |
| `chunks` | Text, position, metadata JSON, neighbour links, `embedded` flag, full-text index (text, title, section, questions) |
| `sessions` / `messages` | Chat history with references, the tool calls of each answer (migration 000021), how it ended (`complete`, `stopped`, `failed`) and which question it replies to |
| `message_feedback` | Thumbs up or down with a copy of the question and answer, so it survives asking again |
| `resume_profiles` | Structured resume fields extracted by a model |
| `user_settings` | Each user's provider keys (encrypted) and defaults |
| `eval_jobs` / `golden_questions` | Evaluation runs and their reports; each user's own golden questions |
| `research_reports` / `research_events` | Deep research reports and their progress events |

<details>
<summary><b>Details: Qdrant points and collections</b></summary>

```
Collection: kb_embeddings_<dimension>     e.g. kb_embeddings_1536

Point { id: <chunk uuid>, vector: [0.023, -0.156, …],
        payload: { document_id, knowledge_base_id, chunk_id, chunk_index } }
```

Search asks Qdrant which chunks match, then loads the text of the fused top results with one `ListSearchableByIDs` query, which also drops chunks whose document is deleted or not ready, so a stale vector never surfaces old text. (Older points still carry a `content` key; it is ignored.)

Collections are named by dimension only. A model with a **different** dimension gets a new collection; a model with the **same** dimension (e.g. OpenAI 1536 → Gemini 1536) writes into the same one, where old and new vectors aren't comparable. Either way, reprocess every document after changing the embedding provider or model.

Full-text search: migration 000002 adds `search_vector tsvector` with a GIN index and a trigger that keeps it in sync; since migration 000019 it also covers the document title, section path and generated questions.

</details>

<details>
<summary><b>Details: Neo4j (optional)</b></summary>

Entities a model extracts (people, organizations, skills, concepts) and their relationships are stored for graph search. Resume knowledge bases get typed relations such as `HAS_SKILL`, `WORKED_AT` and `STUDIED_AT`.

</details>

---

### 5. Search

**In short:** `HybridSearch` runs several searches at once and merges them by rank. Each catches what the others miss.

| Search | Finds | How |
|---|---|---|
| **Vector** | Same meaning, different words | Qdrant cosine similarity ≥ 0.3 |
| **Keyword** | Exact terms, names, codes, also in the title, section or generated questions | Postgres full-text, any word may match |
| **Name** | The exact thing named: `billing-api`, not `billing-api-lite`; `Site MEL-4`, not `Site MEL-46` | Postgres full-text, for names found in at most 200 chunks |
| **Typo** | Misspellings and partial words ("bigtabel", "kestr") | Postgres trigram similarity, only for unknown words |
| **Graph** (optional) | Related entities | Neo4j |

```
query ─▶ embed ─┬─▶ vector  ─┐
                ├─▶ keyword ─┼─▶ few results? expand the query and search again ─▶ RRF ─▶ top candidates
                ├─▶ name    ─┤
                ├─▶ typo    ─┤
                └─▶ graph   ─┘
```

**Rank fusion (RRF)** ignores raw scores, which aren't comparable across searches, and uses only positions. Each list adds `1 / (60 + rank)` to a chunk's total, so a chunk found by several searches rises to the top.

| Chunk | Vector rank | Keyword rank | Score |
|---|---|---|---|
| A | 1 | none | 1/61 = 0.0164 |
| B | 2 | none | 1/62 = 0.0161 |
| C | 3 | 1 | 1/63 + 1/61 = **0.0323** |
| D | none | 2 | 1/62 = 0.0161 |

Final order: **C → A → B ≈ D**. Agreement between searches beats one high score.

<details>
<summary><b>Details: keyword search SQL</b></summary>

`internal/repository/queries.go`:

```sql
WITH q AS (
  SELECT CASE WHEN strpos(w::text, '!') > 0 THEN w            -- keep -exclude as typed
              ELSE replace(w::text, ' & ', ' | ')::tsquery END  -- any word may match
         || to_tsquery('english', $5) AS tsq                    -- plus joined pairs
  FROM websearch_to_tsquery('english', $1) AS w
)
SELECT ..., ts_rank('{0.1, 0.1, 0.1, 0.1}', c.search_vector, q.tsq) AS rank
FROM q, chunks c JOIN documents d ON ...  -- ready, not deleted
WHERE c.search_vector @@ q.tsq
  AND c.knowledge_base_id = ANY($2)
  AND (cardinality($4::text[]) = 0 OR c.document_id = ANY($4))  -- plan scope
ORDER BY rank DESC
LIMIT $3
```

- `to_tsvector('english', …)` tokenizes, drops stopwords and stems.
- `websearch_to_tsquery` alone requires every word, so "what are big table used for" only matched chunks with *big*, *table* and *use*. Words are now OR'd (quoted phrases stay phrases; a query with `-exclude` is kept as typed), and `ts_rank` still puts chunks with more of the words first. Text, title, section and questions weigh the same: on the gate, higher weights for headings ranked worse.
- `keywordCompounds` adds adjacent word pairs joined (`big table` → `bigtable`, up to 8, skipping stopwords).
- `NameSearch` looks for joined names in the query (`billing-api`, or `billing api` typed with a space, up to 4 words), keeps those found in 1 to 200 chunks, and ranks their chunks as a list of its own. Median 4 ms on 38k chunks.
- `normalizeKeywordScores` maps ranks to 0..1 using 5th/95th percentile bounds, so outliers don't squash the rest.

</details>

<details>
<summary><b>Details: typo matching, graph, query expansion, resume routing</b></summary>

**Typo matching** (`pg_trgm`, migration 000013). `fuzzyTerms` takes the query's words of 4+ letters that aren't fillers (at most 6), and `ChunkUnknownTerms` keeps those no searchable chunk contains; usually none, and nothing more runs. Each unknown word is matched by trigram word similarity (`content %> word`, threshold 0.6) on the GIN index `idx_chunks_content_trgm`. At most 300 matches are scored, and the best `topK` become their own list in the fusion (`MatchType: "fuzzy"`). On 100k chunks: about 10 ms typically, 0.24 s worst case (7.8 s before the 300 cap).

**Graph search.** `searchGraph` tokenizes the query, asks Neo4j for matching entities and renders each with its relations, at a fixed score of 0.7 (RRF uses only the order).

**Query expansion (no model).** When vector search returns fewer than `topK/2` results, `expandQueries` makes up to 5 variants (stopwords removed, question words stripped, quoted phrases, delimiter-split parts), and `expandAndSearch` re-searches each with the vector threshold lowered to `0.7 ×` (floor 0.1). The stopword list in `search.go` is used only here.

**Resume routing.** `resolveCandidateDocIDs` checks whether a candidate's full, last or first name appears in the question and limits the vector search to that candidate's documents.

</details>

---

### 6. Reranking (off by default)

**In short:** a cross-encoder can re-score the search results, but it's **off by default** because it didn't pay off. On the 107-question golden set it changed 21 results, 10 for the better and 11 for the worse (MRR 0.845 → 0.840), at about 2 s per question on CPU. The remaining misses are passages search never retrieves, which a reranker can't fix.

- Turn it on with `retrieval.enable_rerank: true` and start the service with `make dev-infra-reranker`.
- The Eval page still shows a "Reranked" column whenever the service is running, so it can be re-measured on new data at no model cost.

<details>
<summary><b>Details: how reranking scores passages</b></summary>

```
hybrid results (up to 20)
  1. remove near-identical chunks (normalized MD5)
  2. build the passage: section + content + generated questions
  3. score with the cross-encoder (fallback: model reranker)
  4. composite score × position prior
  5. threshold filter (model path only)
  6. MMR ─▶ final passages
```

**Cross-encoder** (`reranker/server.py`): FastAPI running `cross-encoder/ms-marco-MiniLM-L-6-v2`, `POST /rerank {"query", "documents"} → {"scores"}`. The Go client (`crossencoder.go`, 120 s timeout) turns logits into 0..1 with a sigmoid and falls back to the model reranker if the service is down. The eval reranks with the cross-encoder only: if it's down, it reports search metrics alone rather than paying for a model call per question.

**Composite score:**

```text
composite = clamp01( (0.6·modelScore + 0.3·baseScore + 0.1·sourceWeight) × positionPrior )
```

- `sourceWeight`: 1.0 vector, 0.95 keyword, 0.9 graph, 0.85 history.
- `positionPrior = 1 + clamp(1 − start/(end+1), −0.05, 0.05)`, a gentle boost for earlier chunks.

**MMR** balances relevance with variety: `mmr = 0.7·relevance − 0.3·maxSimilarityToSelected`. With A (0.90), B (0.88, 80% like A) and C (0.85, 20% like A), it picks A, then C before B.

</details>

---

### 7. Chat

**In short:** `StreamChat` plans the question ([PLANNER.md](PLANNER.md), with examples), gathers the right context for that plan, and streams a cited answer.

```
load history ─▶ save question
             ─▶ plan ─┬─ lookup ──── search ─▶ (rerank) ─▶ add neighbours ─▶ top 16 within the budget
                      ├─ summarize ─┐
                      ├─ compare ───┴─ gather documents (an equal share each)
                      ├─ clarify ──── ask which document (no search, no model call)
                      ├─ conversation  the last answer (no search)
                      └─ unclear ──── ask to rephrase (no model call)
                 ─▶ format context ─▶ stream the answer ─▶ save answer
```

| Plan | Context sent to the model |
|---|---|
| `lookup` | Search results, optionally limited to certain documents |
| `summarize` | Each document whole if it fits its share of 24k characters; otherwise its stored summaries, or an outline plus excerpts spread across it |
| `compare` | Like summarize, an equal share per document (up to 4), plus each one's passages that best match the question |
| `clarify` | None: the reply asks which document is meant and offers buttons |
| `conversation` | "Make it shorter", "thanks": the last answer with its citations, no new sources |
| `unclear` | None: gibberish is never answered from an earlier question. If a passage has all its words, it is looked up after all |

- Answers use temperature 0.2 so they stay close to the sources, cite with `[n]`, and end with 2–3 suggested follow-up questions.
- If the search fails, the user gets an error; if it finds nothing, a reply saying so, without a model call. The model never answers a question about the documents without sources.
- A lookup ends with a note the app writes from the sources (`chat_evidence_note.go`): the lines closest to the question, names no source is about, and for a yes/no question the words no source has. It costs no model call and keeps small models from mixing up lines.
- A stopped or failed answer is saved with the text written so far. Trying again or editing the last question replaces that turn, so the model never reads the discarded answer.
- A question that asks 2 or 3 separate things gets a search for each, and the best 2 passages of every search are kept first (`chat_parts.go`).
- The chat UI selects whole knowledge bases, not documents; the planner works out which document "it" or "these" means.

<details>
<summary><b>Details: the planner</b></summary>

One model call (`planner.go`) decides **what** is asked; fixed operations decide **how** to fetch it. It sees the question, the conversation, and a **catalog** of the KBs' ready documents with short ids and, when summarized, their summary's first sentence:

```
D1: Kafka.pdf (selected) — Kafka operations handbook.
D2: Redis.md (cited)
```

*selected* are `document_ids` the client sent; *cited* are the documents of the previous answer's references, which is what "these" or "it" usually means. It replies with JSON:

```json
{"operation": "compare", "documents": ["D1", "D2"], "query": "What do Kafka.pdf and Redis.md suggest?", "searches": [], "clarify": "", "options": []}
```

`resolvePlan` then applies rules, so a wrong reply can't widen the scope: unknown ids are dropped; a selection is a hard limit; an operation without documents takes the implied ones (named by title, the only document, the cited ones, or a small KB's documents) or becomes `clarify`; an unknown operation is `lookup`; a rewrite that lost the user's own words is dropped for the message itself. A lookup is limited to a document only when its full title with extension is in the question; bare names like "notes" never narrow it.

A clarifying reply ends with the same `:::followups` block the answer model writes, shown as buttons: "Summarize Kafka.pdf", "Compare Kafka.pdf and Redis.md", or the planner's own `options`. Clicking one sends a question that names the document, so the title rule makes it land. To add a kind of question, add one entry to `questionKinds` (`chat_kinds.go`): when to choose it and what to gather.

**Cost.** For follow-ups the planner replaces the query-rewrite call, so no extra call. A first question calls it only when its wording may need more than a lookup (`needsPlanning`: summary, overview, compare, "this document", "these", "and also", several question marks…). If the planner fails or replies with something unreadable, the question is a lookup. `conversation.enable_planner: false` turns it off. When the first search lacks a fact (it names the system a site uses, but not who owns it), the model can search again, at one extra model call each time: only when a source is about the question, only for something such a source names, at most twice, through the `search_knowledge_base` tool (OpenAI, DeepSeek; new tools are added in `toolsFor`, `chat_tools.go`), or once through a hidden first line of the reply (the other providers, `chat_second_search.go`).

For a long document with a stored summary, the context is that summary, the best-matching passages (for a comparison), then the section summaries in order, as many as fit. Without one, it is an outline plus excerpts picked with `spreadOrder` (0, n/2, n/4, 3n/4…) so any budget covers the whole document; the task note tells the model which it got.

</details>

<details>
<summary><b>Details: adding neighbours and the context budget</b></summary>

`buildPassages` (`context_passages.go`):

1. A short hit (< 350 characters) grows by whole chunks, next then previous, up to 2 on each side, while it is still short or fits in 850 characters. A hit is never cut. One query loads the windows of all short hits:

   ```sql
   SELECT c.* FROM chunks c
   WHERE c.id IN (
     SELECT n.id FROM chunks h
     JOIN chunks n ON n.document_id = h.document_id
      AND n.chunk_index BETWEEN h.chunk_index - 2 AND h.chunk_index + 2
     WHERE h.id = ANY($1))
   ORDER BY c.document_id, c.chunk_index;
   ```

   20 hits in a 200k-chunk table take about 2 ms (the old version walked the links one query at a time, up to 5 per hit).
2. Hits of one document that overlap or touch become one passage, so no text is sent twice. The splitter's `start`/`end` offsets remove the overlap between chunks, and `header_chars` a repeated table header.

Then `filterTopK` keeps the best `rerank_top_k` (16) and `withinBudget` leaves out passages that don't fit in `context_budget_chars` (20,000 characters, about 5k tokens; the first result is always kept). For a follow-up, up to two passages the last answer cited keep a place if they are about the question, so it needn't search for them again.

</details>

<details>
<summary><b>Details: chat API and streamed events</b></summary>

`POST /api/v1/chat/:session_id` with `{query, knowledge_base_ids, document_ids?, provider?, model?, replace?}`. `replace` is the id of the chat's last question, to ask this one in its place. `document_ids` limits the chat to those documents; each must belong to the user and to one of the given KBs (else 404).

The response is Server-Sent Events, each `{"type": …, "data": …}`:

| Type | Data | When |
|---|---|---|
| `turn` | `{question_id, answer_id}`, the ids the turn is saved under | Once, first |
| `thinking` | `{content}`, a stage label such as "Searching your knowledge base" or "Reading Kafka.pdf" | As it works |
| `references` | `{references: [...]}`: chunk text, `document_title`, `chunk_index`, `section`, `page`, `match_type`, `score` | Before the answer, and again when another search adds sources |
| `tool_call` | `{tool, input}`, saved with the answer; the UI shows how often the search tool was used | Each time the model searches again |
| `stream` | `{content, reset?}`, answer tokens; `reset` drops the text so far | Repeatedly |
| `complete` / `error` | none / `{message}` | Once, at the end, written only by `StreamToSSE` (comments keep an idle stream open) |

The prompts ask for scannable Markdown (headings, lists, bold key terms, tables), inline `[n]` citations matching the source numbers, and a trailing `:::followups` block. The UI shows citations as chips (hover to preview, click to open the document at that passage; PDFs open on the page with the text highlighted) and follow-ups as buttons; `modelHistory` removes the block and the citation numbers before an answer is reused as history, and keeps the history within `history_budget_chars`.

**Quick research** (`POST /api/v1/research/chat`) uses the same format with `web_sources` instead of `references`. It accepts an optional `history` (up to 8 messages); a follow-up is first rewritten into a standalone search query. Research threads are kept in the browser (`localStorage`, per user).

</details>

---

### 8. Deep research

**In short:** a background job that plans a report, researches each section in parallel from the web and/or your knowledge bases, and assembles a long Markdown report with citations. The browser follows its progress live.

```
question ─▶ scout ─▶ plan: title, sections, search queries
                       │  one worker per section, at most 3 at once
                       ▼
            gather sources ─▶ take notes ─▶ fill gaps (one extra round) ─▶ write the section
                       │
                       ▼
            assemble: intro and conclusion, citations renumbered, reference list ─▶ saved report
```

- **Citations can't be invented:** the model only cites source ids it was given, and the reference list is built in code.
- **It uses the user's own keys only** (model, search engine, embeddings), never the server's Ollama.
- **Limits:** one active run per user, 2 server-wide, 15 minutes per run. Presets `quick`, `standard`, `deep` are in `config/config.yaml` under `deep_research:`.

<details>
<summary><b>Details: page reading, keys, limits and failures</b></summary>

- **API.** `POST /api/v1/research/reports` returns `202`; the browser watches `GET …/:id/events` over SSE.
- **Page reading.** Pages are read through an SSRF-guarded fetcher: private, loopback, link-local, CGNAT, NAT64 and other special-purpose ranges are blocked at dial time; 10 s timeout, 2 MB cap, at most 3 redirects. At most 60k characters per source are split into passages, and BM25 picks up to 150 for the cross-encoder. If the search provider returns full page text (Tavily `raw_content`), it's used instead of fetching. Both count toward `pages_read`; only fetches count against `max_pages`.
- **Who pays.** Only the user's own model key (or their own Ollama URL). Without one, `POST /reports` answers 400 "Deep research uses your own API key. Add one in Settings." Web search uses the user's search keys (Tavily, SerpAPI, Brave, or the deployment's `SEARXNG_URL`), capped by `max_web_searches`. KB runs also need the user's embedding key; KB-only runs make no paid search calls.
- **Single instance.** Live runs and their subscribers are kept in process memory, so run one app instance (scaling out needs a shared lock and event fan-out). On startup, reports still `queued` or `running` are marked failed ("Interrupted by a server restart"); on a graceful shutdown they're cancelled and marked "Interrupted by a server shutdown".
- **No evidence, no prose.** A section with no notes (after one retry of unreadable notes JSON) says "Not enough sources were found for this section." without calling the writer. If no section has notes, the run fails with "Couldn't gather enough sources to write a report". If every search failed, it fails with "Web search failed" or "Knowledge base search failed", or names a rejected key ("<Engine> rejected your key", "Embedding key was rejected").

</details>

---

### 9. Keys and model settings

**In short:** no paid API key lives on the server. Each user saves their own keys in Settings; they're stored encrypted and attached to each of that user's requests.

| Capability | Ready when |
|---|---|
| `embedding` | The user saved an embedding key, or the server's embeddings need none (Ollama, keyless OpenAI-compatible) |
| `model` | A personal model key, a personal Ollama URL, or the server's Ollama is enabled |
| `personal_model` | As `model`, but the server's Ollama doesn't count |
| `search` | The user saved a search key, or `SEARXNG_URL` is set |

Chat needs `embedding` and `model`; quick research `model` and `search`; deep research `personal_model` plus `search` (web) and/or `embedding` (KBs). Uploads made before an embedding key exists wait as `awaiting_key`; **Process** queues them once a key is saved.

<details>
<summary><b>Details: encryption, settings API and providers</b></summary>

- `SettingsService.WithUserKeys` decrypts a user's keys at the start of a request and puts them on the request context (`llm.WithClients`, the embedding key, a search registry). Services read keys only from the context, never from config.
- Keys are encrypted with **AES-GCM**, keyed from `JWT_SECRET`.
- `GET /api/v1/settings` returns provider status, masked key hints, models and base URLs, never raw keys. `PUT /api/v1/settings` saves keys and the default provider/model. `POST /api/v1/settings/test` tries a key.
- Providers: OpenAI, Anthropic Claude, Google Gemini, DeepSeek, Ollama. Fallback order: OpenAI, Claude, Gemini, DeepSeek, Ollama. Requests with tools go to OpenAI's Responses API with `store: false`; its newer models take tools only there.

**Gemini chat** (`llm/gemini.go`) uses the native API (`models/{model}:generateContent`, streaming via `:streamGenerateContent?alt=sse`) with the key in the `x-goog-api-key` header, never the URL. System messages become `systemInstruction`, the assistant role becomes `model`, and consecutive same-role messages are joined. Thinking tokens count against `maxOutputTokens`, so the client never asks for fewer than 2,048; thought parts are dropped from the answer. A blocked prompt or empty answer is an error. Google answers an invalid key with 400 `API_KEY_INVALID`; that and 401/403 count as a rejected key. Default model: `GEMINI_CHAT_MODEL` (`gemini-3.5-flash-lite`).

</details>

---

### 10. Evaluation

**In short:** three ways to measure quality, from cheap to thorough.

| Tool | Measures | Runs |
|---|---|---|
| **Eval page** (search only: `cmd/eval`) | Whether search finds what a golden set needs, whether it reaches the chat and, if asked, how good the chat's answers are | On demand, on your data |
| **Eval gate** (`cmd/evalgate`) | The same, on a fixed corpus, against a committed baseline | **Every pull request**: fails the build if search gets worse |
| **Chat eval** (`make chat-eval`) | Planner decisions and answer quality, graded by a model | On demand and nightly, report only |

A retrieved chunk counts as relevant if it contains one of the question's facts as whole words (lowercased, punctuation stripped, whitespace collapsed). Questions the documents don't answer are left out of the search metrics.

```text
Hit@K       = questions with every needed fact in the top K / questions evaluated
MRR         = mean of 1 / rank of the chunk that completes the facts
Recall@K    = mean share of the needed facts in the top K
Precision@K = mean of relevant chunks in the top K / K
nDCG@K      = DCG / ideal DCG
MAP         = mean average precision

Answer score   = (correct − wrong) / graded answers; "not found" counts 0 (CRAG)
Faithfulness   = claims the sources support / claims in the answer (RAGAS)
Context recall = reference facts the sources state / reference facts (RAGAS)
```

<details>
<summary><b>Details: golden sets and eval runs</b></summary>

Golden set format (`internal/evaldata/golden.json`, a file uploaded on the Eval page, or the user's own set, built there from answers rated thumbs down):

```json
{ "default_kb_ids": [],
  "queries": [
    { "query": "What year was the refund policy last updated?", "evidence": ["2024"], "expected_answer": "2024" },
    { "query": "Which team owns billing, and who leads it?", "facts": ["Team Heron", ["Ana Ruiz", "A. Ruiz"]], "question_type": "two_part" },
    { "query": "What is the CEO's phone number?", "unanswerable": true } ] }
```

`evidence` lists wordings of one fact, any of which counts; `facts` lists several facts, all needed. `question_type` groups the results. Grading the answers (`answer_score.go`, `grade_answers` on a job) saves nothing and makes 3 model calls per question, plus one per extra search; five failures in a row stop it.

Runs from the Eval page are background jobs (`POST /api/v1/eval/jobs`, then `pending → processing → completed | failed`), saved in `eval_jobs`; the UI polls every 6 seconds. Each run records what it ran on (migration 000014): the golden file's name, the question count, and a snapshot of the knowledge bases searched, so a run still says what it searched after a KB is renamed or deleted (deleted ones are struck through).

</details>

<details>
<summary><b>Details: the eval gate in CI</b></summary>

`.github/workflows/eval-gate.yml`, `cmd/evalgate`, `internal/evalgate`:

```
internal/evaldata/gate/corpus/*    ─▶ real ingestion: DocReader → chunks → Ollama embeddings → Qdrant + Postgres
internal/evaldata/gate/golden.json ─▶ 111 questions, top 5 ─▶ compare with baseline.json
                                                                ├─ within tolerance ─▶ pass
                                                                └─ below ─▶ fail, listing the questions that moved
```

- **Fixed inputs.** Four fictional documents (Markdown, PDF, Word and CSV) and their golden set, including vague, reworded questions. Embeddings run on Ollama 0.15.5 with `nomic-embed-text:v1.5`, both pinned, inside the job: no secrets, so pull requests from forks are checked too. No chat model runs, so there are no generated questions or summaries; the gate measures parsing, chunking, embedding and search.
- **Context hit.** Each question also runs through the chat's own passage steps (`ScoreContext`), to check that the evidence reaches the answer model. Hit@20, Hit@50, context size and repeated text are shown but not gated. Twelve two-part questions must have the evidence for both parts in the context.
- **Tolerance.** A metric fails only when it drops by more than its tolerance in `baseline.json`: 0.02 for MRR, nDCG@5 and MAP; 2 questions for Hit@1; 1 for Hit@5 and context hit. Precision@5 is shown but not gated. A run with another embedding model, or with questions that errored, fails outright.
- **Report.** The job summary shows a table per metric and the questions that got worse or better.
- **Updating the baseline.** After an intended change, run `make eval-baseline` (or the workflow by hand with *update baseline*, which uploads `baseline.json` as an artifact), commit the file, and explain why in the pull request. Improvements become the new floor the same way.
- **Locally:** `make eval-gate` runs the same check against `make dev-infra` and a local Ollama, with its own eval user and Qdrant collection, and deletes its knowledge base afterwards.

</details>

<details>
<summary><b>Details: chat evals</b></summary>

`cmd/chateval` scores the planner and answers on fixed, made-up documents (`internal/evaldata/planner.json`, `answers.json`). It reads no stored data and calls only the model (`$OPENAI_API_KEY`; `-model`, default `CHAT_MODEL`), so runs are comparable.

- **Planner** (54 questions, about 47 model calls): runs the real `planQuestion` over a 6-document catalog, with optional history and selection, and checks the operation, the exact documents, the rewritten query and whether separate questions are split. A clarifying reply must offer follow-ups.
- **Answers** (12 questions, 24 calls): runs the real context formatting and answer generation over each case's sources. Citations are checked in code (every `[n]` must exist, required ones must be cited). A judge model (`-judge-model`, default the same) grades which required facts are stated, lists unsupported statements, and checks that unanswerable questions are declined.

```text
planner:  operation right · documents right · both
answers:  fact recall · all facts · faithful · citations right · declines right
```

The judge is a model grading a model: read its `unsupported` list before acting on a number.

**In CI** (`.github/workflows/chat-eval.yml`): nightly and on demand, with the `OPENAI_API_KEY` repository secret; the report goes to the job summary. It never blocks a pull request, because answers vary a little between runs and each run costs about 120 model calls.

</details>

---

### 11. Load testing DocReader

**In short:** `make loadtest` streams files to DocReader at several concurrency levels and reports throughput and latency, using the same client as the server.

```bash
make loadtest ARGS="-gen-mb 2 -c 1,2,4"            # generated 2 MB Markdown
make loadtest ARGS="-file samples/,big.pdf -n 20"  # your own files
```

```
 conc    ok   err  docs/min    MB/s      p50      p95
    1     8     0     122.8    4.09    482ms    513ms
    2     8     0      83.5    2.78    1.38s    1.52s
    4    16     0      67.8    2.26    3.66s    3.98s
```

**Throughput falls as concurrency rises:** parsing is CPU-bound Python, so one process parses one file at a time (the GIL). Scale with more DocReader processes or containers, and keep `INGEST_WORKERS` near what they sustain.

<details>
<summary><b>Details: flags and reading the results</b></summary>

Flags: `-addr` (default `$DOCREADER_ADDR`), `-c` levels, `-n` parses per level, `-timeout`, `-chunk-size`, `-overlap`, `-warmup` (one untimed parse first, so OCR model loading isn't measured). Failures are counted by gRPC code. Run `docker stats` alongside for CPU and memory.

- **Memory grows with concurrency:** each parse holds its file, the text and all chunks.
- **A timed-out parse keeps running in DocReader** and slows later requests; restart DocReader between runs that hit timeouts.

</details>

---

## Part 3: Reference

### API overview

All routes except register, login and `/health` need a `Bearer` token.

| Area | Endpoints |
|---|---|
| Auth | `POST /api/v1/auth/register`, `POST /api/v1/auth/login`, `GET /api/v1/auth/me` |
| Knowledge bases | `GET, POST /knowledge-bases` · `GET, PUT, DELETE /knowledge-bases/:id` · `GET /knowledge-bases/:id/profiles` |
| Documents | `POST, GET /knowledge-bases/:id/documents` · `GET, DELETE /documents/:id` · `GET /documents/:id/chunks` · `GET /documents/:id/file` · `GET /documents/:id/profile` · `POST /documents/:id/process` · `POST /documents/process-pending` |
| Chat | `GET, POST /sessions` · `PUT, DELETE /sessions/:id` · `GET /sessions/:id/messages` · `POST /chat/:session_id` (SSE) · `PUT, DELETE /messages/:id/feedback` |
| Search | `POST /search` |
| Research | `GET /research/providers` · `POST /research/chat` (SSE) |
| Deep research | `GET, POST /research/reports` · `GET, DELETE /research/reports/:id` · `GET /research/reports/:id/events` (SSE) · `POST …/:id/cancel` · `GET …/:id/download` |
| Settings | `GET, PUT /settings` · `POST /settings/test` |
| Evaluation | `GET /eval` · `POST /eval` · `GET, POST /eval/jobs` · `GET, DELETE /eval/jobs/:id` · `GET /eval/feedback` · `GET, POST /eval/golden` · `DELETE /eval/golden/:id` |

Paths after the first row are under `/api/v1`.

### Configuration

Settings come from `config/config.yaml` (behaviour) and environment variables (deployment). The most useful ones:

| Setting | What it does | Default |
|---|---|---|
| **Chunking** | | |
| `chunk_size` | Characters per chunk | 512 |
| `chunk_overlap` | Characters shared with the next chunk | 50 |
| **Retrieval** | | |
| `embedding_top_k` | Search candidates per question | 20 |
| `vector_threshold` | Minimum cosine similarity | 0.3 |
| `enable_query_expansion` | Re-search with query variants when results are few | true |
| `enable_rerank` | Rerank chat results | false |
| `rerank_threshold` | Minimum composite score (model reranker only) | 0.5 |
| `RERANKER_URL` | Cross-encoder endpoint | empty (model fallback) |
| **Chat** | | |
| `enable_planner` | Plan each question | true |
| `enable_second_search` | Let the model search again for a fact the first search lacks | true |
| `enable_rewrite` | Rewrite follow-ups into standalone questions | true |
| `rerank_top_k` | Passages kept for the answer | 16 |
| `context_budget_chars` | Maximum characters of lookup context (0 = no cap) | 20000 |
| `answer_temperature` | Sampling temperature of answers | 0.2 |
| `max_rounds` | Conversation turns sent as history | 5 |
| `history_budget_chars` | Maximum characters of that history; the last turn is always whole (0 = no cap) | 8000 |
| **Ingestion** | | |
| `summarize_documents` | Write document summaries (≤ 25 model calls each; users can opt out) | true |
| `INGEST_WORKERS` | Documents processed at once | 2 |
| `INGEST_MAX_PER_USER` | One user's documents processed at once (0 = no cap) | 1 |
| `DOCREADER_TIMEOUT_MINUTES` | Maximum parse time per document | 30 |
| `BATCH_EMBED_SIZE` / `CONCURRENCY_POOL_SIZE` | Embedding batch size / parallel batches | 5 / 5 |
| **Limits** | | |
| `MAX_DOCS_PER_KB` | Documents per knowledge base (0 = no limit) | 100 |
| `MAX_STORAGE_MB_PER_USER` | Total file size per user (0 = no limit) | 2048 |

### Design decisions

| Decision | Why |
|---|---|
| **The `documents` table is the queue** | One less service to run; `FOR UPDATE SKIP LOCKED` and leases give safe, resumable work |
| **Chunk text only in Postgres** | Qdrant stays small; search loads text for the final results and drops stale vectors |
| **Rank fusion instead of score blending** | Vector and keyword scores aren't comparable; ranks are |
| **Structure-aware chunking** | Chunks that cut lists and rules in half hurt every later step |
| **A planner, not one code path per wording** | New kinds of question become new plans over the same few operations |
| **Reranker off by default** | Measured: no gain on the golden set, about 2 s per question |
| **Keys per user, never on the server** | Each user pays for their own usage; nothing secret in `.env` |
| **An eval gate on every pull request** | Search quality can't silently get worse |
| **No Redis** | It was unused and removed |

Several ideas (generated questions per chunk, linked chunks, enriched rerank passages) were inspired by [WeKnora](https://github.com/Tencent/WeKnora).
