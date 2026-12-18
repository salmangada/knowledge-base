# User-Owned Keys — Design

Date: 2026-12-18 · Status: approved · Branch: `feat/v2-changes`

## 1. Intent

Every key that costs money moves out of `.env` and into each user's Settings.
The server no longer pays for anyone's embeddings, chat, or search. `.env`
keeps only infrastructure: database, JWT secret, Qdrant, Neo4j, DocReader,
reranker, the SearXNG address, and *which* embedding model the deployment uses.

What the user asked for, in their words:

- "we should no more manage the key via .env"
- "make one section as embedding option in setting"
- "users need to add the embedding key first then only they can chat"
- "user can still upload the doc and it stays pending, once the user adds
  embedding key, they can click and start processing"
- "we can add the key for search tools as well (one key is mandatory for search
  and deep search)"
- "I see only serpapi and tavily on the UI dropdown" — every engine should be
  listed.

### Goals

- Settings gets two new sections, **Embeddings** (first) and **Search engines**,
  beside the existing model providers section.
- Keys from `.env` are ignored. No request ever falls back to a server key.
- Uploads never fail for lack of a key: they wait, and the user starts them.
- The UI tells the user exactly which key a blocked action needs, without long
  messages inside the input bar (see §8, a rule from the last review round).

### Non-goals

- Per-user choice of embedding *model*. The deployment chooses it (§3).
- Migrating existing `.env` keys into a user's settings automatically.
- Re-indexing when the deployment changes its embedding model.
- Admin roles, quotas, or billing.

### Anti-goals (a failure even if it "works")

- A user's documents embedded with a different model than the rest of the
  index: search would silently return nonsense.
- Any code path that quietly uses a key from `.env` after this change.
- A key leaving the server in an API response, a log line, or an error message.

## 2. Approaches considered

**A. Server key for embeddings, user keys for chat and search.** Simplest,
keeps uploads instant. Rejected by the user: the server would still pay.

**B. User key for everything; the deployment fixes the embedding model
(chosen).** Vectors from one model are identical whichever key requested them,
so per-user keys keep the shared index consistent. Uploads wait for a key.

**C. User picks their own embedding provider and model.** Needs a Qdrant
collection per model and dimension, per-user routing at search time, and a
re-index story. Much larger; no request for it.

## 3. Key concept: who chooses what

| Thing | Chosen by | Where |
|---|---|---|
| Embedding provider | Deployment | `EMBEDDING_PROVIDER`: `openai` (also what `auto`/empty now mean), `ollama`, `deepseek`, `openai-compatible` |
| Embedding model | Deployment | `EMBEDDING_MODEL`; for `ollama`, `OLLAMA_EMBEDDING_MODEL` |
| Embedding dimension | Deployment | `EMBEDDING_DIMENSIONS`; for `ollama`, detected at startup (fallback 768) |
| Embedding base URL | Deployment | `openai`: `OPENAI_BASE_URL`; `openai-compatible`: `EMBEDDING_BASE_URL`; `deepseek`: fixed `https://api.deepseek.com/v1`; `ollama`: `OLLAMA_BASE_URL` |
| Embedding needs a key? | Deployment | yes, except `ollama`, and `openai-compatible` with `EMBEDDING_REQUIRES_KEY=false` (new, default `true`, for keyless local servers such as vLLM or TEI) |
| Embedding API key | User | Settings → Embeddings (one key, for whichever provider the deployment uses) |
| Chat/research model keys (OpenAI, Claude, DeepSeek) | User | Settings → Model providers (exists today as "Providers") |
| Ollama base URL | Deployment default, user may override | unchanged |
| Search keys (Tavily, SerpAPI, Brave) | User | Settings → Search engines |
| SearXNG address | Deployment | `SEARXNG_URL` |

**Why the deployment fixes the embedding model:** all users share one Qdrant
collection with one vector size, and a question is matched against chunks by
comparing vectors. Two different models produce numbers that cannot be
compared. The same model with two different keys produces identical vectors,
so a per-user key is safe and a per-user model is not.

**Why `auto` now means OpenAI:** today `auto` picks Ollama when
`OLLAMA_ENABLE=true` and `OPENAI_API_KEY` is empty, else OpenAI. Once that
variable is ignored, the old rule would quietly switch a deployment like this
one (Ollama on for chat, OpenAI key in `.env`, so OpenAI 1536-dimension
embeddings) to Ollama 768-dimension embeddings. Qdrant collections are named by
dimension (`<collection>_<dim>`), so nothing would error: every existing
document would just vanish from search. Pinning `auto` to OpenAI keeps existing
deployments on the model they already use. A deployment that relied on
`auto` → Ollama must now set `EMBEDDING_PROVIDER=ollama` (README upgrade
note). At startup the server logs the resolved provider, model, and dimension.

**Why SearXNG stays a deployment setting:** it needs an address, not a key. A
user-typed address would make the server send requests wherever the user
points it (server-side request forgery). Guarding against that also blocks
`localhost`, where SearXNG normally runs, so a per-user address would not work
anyway. When `SEARXNG_URL` is set it is free for every user.

**When embeddings need no key:** if `EMBEDDING_PROVIDER=ollama`, or
`openai-compatible` with `EMBEDDING_REQUIRES_KEY=false`, the server's own
endpoint does the work for free. The Embeddings section then shows "Handled by
this server" and embeddings count as ready for every user.

The settings API and the embedding Test always use these *resolved* values
(provider, model, dimension), never the raw environment variables.

## 4. Readiness rules

One function decides what a user can do; the API and the UI both use it.

| Capability | Ready when |
|---|---|
| `embedding` | user saved an embedding key, or the deployment's embeddings need no key (§3) |
| `model` | user has a personal model key (OpenAI/Claude/DeepSeek), a personal Ollama URL, or the server's Ollama is enabled |
| `personal_model` | as `model`, but the server's Ollama does not count (deep research rule, unchanged) |
| `search` | user saved at least one search key, or `SEARXNG_URL` is set |

| Action | Requires |
|---|---|
| Upload a document | nothing; saved as `awaiting_key` if `embedding` is not ready |
| Process a document | `embedding` |
| Chat | `embedding` and `model` |
| Quick research | `model` and `search` (login now required) |
| Deep research, web | `personal_model` and `search` |
| Deep research, KBs | `personal_model` and `embedding` |
| Deep research, both | `personal_model`, `search` and `embedding` |
| Evaluation (jobs, and the synchronous `GET`/`POST /api/v1/eval`) | `embedding` and `model` |

**Server Ollama counts for chat** (my call): it costs nothing external, so the
"no server keys" goal is not touched. Deep research keeps the stricter rule
the user already approved.

## 5. Data

`user_settings.settings` is JSONB, so no migration is needed for keys. The
model gains two fields, each key AES-GCM encrypted exactly like model keys
today:

```go
type UserSettings struct {
    // existing fields …
    Embedding EmbeddingSettings          `json:"embedding"`
    Search    map[string]SearchSettings  `json:"search"`   // tavily | serpapi | brave
}
type EmbeddingSettings struct{ APIKey string `json:"api_key,omitempty"` }
type SearchSettings   struct{ APIKey string `json:"api_key,omitempty"` }
```

Documents gain one status value, `awaiting_key` (the column is `VARCHAR(50)`,
no migration). Status flow:

```
upload ─┬─ embedding ready ──▶ pending ─▶ processing ─▶ ready | failed
        └─ not ready ────────▶ awaiting_key
awaiting_key | failed ── Process ──▶ pending ─▶ …
```

**Encryption note:** the encryption key is derived from `JWT_SECRET` (existing
behaviour). Changing `JWT_SECRET` makes every saved key unreadable; users must
re-enter them. Documented in README; not changed here.

## 6. Backend

### 6.1 Per-user keys travel in the context

Today `SettingsService.WithClients(ctx, userID)` attaches per-user LLM clients.
It becomes `WithUserKeys(ctx, userID)` and attaches three things:

1. LLM clients, built only from the user's keys, plus the server Ollama client
   when `OLLAMA_ENABLE=true`. The server-level OpenAI/Claude/DeepSeek clients
   are removed from `main.go`.
2. An embedding client: `embedding.WithKey(ctx, key)`. `EmbeddingService.Embed`
   and `BatchEmbedWithPool` read the key from the context; with none (and a
   provider other than Ollama) they return `ErrNoEmbeddingKey`.
3. A search registry built from the user's search keys plus SearXNG:
   `websearch.WithRegistry(ctx, reg)`. `ResearchService` and the deep research
   service read the registry from the context instead of holding a global one.

Handlers that call it: chat, quick research, deep research create, the KB
search endpoint, evaluation (job create and the synchronous `GET`/`POST
/api/v1/eval`), document process/upload. Background
work re-resolves from the owner's user ID because the request context ends:
document processing (uploader), evaluation jobs (job owner). Deep research
already keeps the request's values (`context.WithoutCancel`).

**Why the context, not parameters:** this is how the code already carries
per-user LLM clients, so search, chat, and the deep research pipeline pick up
the user's embedding key and search engines without new parameters through
every layer.

### 6.2 Config

Removed from `config.go`, `config.yaml`, `.env.example`, `docker-compose*.yml`:
`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `DEEPSEEK_API_KEY`, `EMBEDDING_API_KEY`,
`TAVILY_API_KEY`, `SERPAPI_KEY`, `BRAVE_API_KEY`, `RESEARCH_SEARCH_PROVIDER`.
If any is still set at startup, log once: "`<NAME>` is ignored: keys are now
saved per user in Settings". Base URLs (`OPENAI_BASE_URL`, `DEEPSEEK_BASE_URL`,
`EMBEDDING_BASE_URL`) stay as deployment defaults.

`EMBEDDING_REQUIRES_KEY` is added (default `true`; honoured only for
`openai-compatible`). `auto`/empty `EMBEDDING_PROVIDER` resolves to `openai`
(§3).

The `cmd/eval` CLI is a developer tool run outside the server. Today it reads
`cfg.LLM.OpenAIKey` through `config.Load()` and has its own copy of the
`auto` rule; both go. New work: it gets an `--embedding-key` flag (falling back
to `OPENAI_API_KEY` read directly from its own environment) and a
`--llm-key` flag likewise, and uses the same provider resolution as the
server. The server never reads those variables.

### 6.3 Document processing

- `Upload`: if `embedding` is not ready, save with `awaiting_key` and do not
  start processing. Otherwise unchanged.
- `POST /api/v1/documents/:id/process` — owner only; allowed from
  `awaiting_key` or `failed`; `409` from other states; `400` "Add your
  embedding key in Settings" when not ready. Deletes the document's old chunks
  and vectors first (a failed run may have left some), sets `pending`, starts
  processing with the owner's keys. Returns the document.
- `POST /api/v1/documents/process-pending` — body `{knowledge_base_id?}`;
  starts every `awaiting_key` document of the caller (optionally in one KB).
  Returns `{started: n}`. Same `400` when not ready.
- Indexing helpers that call a model (chunk questions, CV parsing, entity
  extraction) use the uploader's model: their default provider if usable,
  else the first usable one, else they are skipped and the document still
  becomes searchable. These steps never fail a document for lack of a model.
- On startup, documents left in `pending` or `processing` are marked `failed`
  with "Interrupted by a server restart" so the Retry button can restart them.
  (Processing runs in a goroutine started at upload, so after a restart nothing
  would ever pick up a `pending` row.)
- A wrong embedding key fails the document with "Embedding key was rejected"
  (the provider's message is not shown verbatim; it can echo key fragments).

This also closes an old gap: failed documents now have a retry.

### 6.4 Settings API

`GET /api/v1/settings` adds:

```json
{
  "embedding": { "provider": "openai", "model": "text-embedding-3-small",
                 "needs_key": true, "has_key": false, "key_hint": "" },
  "search": {
    "tavily":  { "has_key": true,  "key_hint": "tvly-12…abcd" },
    "serpapi": { "has_key": false, "key_hint": "" },
    "brave":   { "has_key": false, "key_hint": "" },
    "searxng": { "configured": false }
  },
  "readiness": { "embedding": false, "model": true,
                 "personal_model": true, "search": true }
}
```

`ProviderView.Configured` and `KeyHint` stop reading `.env` keys.

`PUT /api/v1/settings` accepts `embedding: {api_key}` and
`search: {tavily: {api_key}, …}` with the same semantics as model keys: absent
= unchanged, `""` = remove, value = encrypt and save.

`POST /api/v1/settings/test` — body `{target, api_key?}` where `target` is
`embedding`, `tavily`, `serpapi`, or `brave`. Uses the given unsaved key, else
the saved one. Embedding: embeds "test" and checks the vector length equals the
deployment's dimension ("This key can't use text-embedding-3-small" on a
model error, "Wrong vector size" on mismatch). Search: one query, `max 1`
result. Returns `{ok: true}` or `{ok: false, message}`; a provider's raw error
is never returned. A search test spends one query of the user's quota; the
button says so.

### 6.5 Research API

- `GET /api/v1/research/providers` now requires login and returns every engine:
  `[{id, name, available, reason?}]`, order tavily, serpapi, brave, searxng.
  `reason` is `"no_key"` or `"not_configured"` (SearXNG without `SEARXNG_URL`).
- `POST /api/v1/research/chat` now requires login; `400` with "Add a search
  key in Settings" / "Add a model key in Settings" when not ready.
- "Auto" engine = first available in the order above.
- Deep research `POST /reports`: adds the `search` and `embedding` checks from
  §4 with the same messages. Search-call caps per run are unchanged.

## 7. Frontend

### 7.1 Settings

Today's sections are Account, Default model, Providers. New order:
**Account**, **Embeddings**, **Default model**, **Model providers** (today's
"Providers", renamed so it reads clearly next to Search engines), **Search
engines**. The left nav is built from the same list, so it gains the two new
entries. The save bar is unchanged.

```
Embeddings                                         ● Required
  Model  text-embedding-3-small · OpenAI   (set by this server)
  API key  [ sk-…                      ] [show] [Test]
  Used to index your documents and search them. Uploads wait until this is set.

Search engines                    Needed for Quick and Deep research
  Tavily   [ key… ] [Test]   ✓ saved
  SerpAPI  [ key… ] [Test]
  Brave    [ key… ] [Test]
  SearXNG  Provided by this server            (or: Not set up on this server)
```

`Test` sends the typed key without saving it. Same show/hide and "Remove my
saved key" controls as model keys.

### 7.2 Setup checklist (shared)

A small `SetupChecklist` card used wherever an action is blocked. It lists only
the missing items, each linking to its Settings section (`/settings#embeddings`
etc.):

```
Finish setup to start chatting
  ○ Add an embedding key        → Settings
  ✓ Model key
```

- **Chat:** shown in the empty state when `embedding` or `model` is missing;
  composer disabled, reason in the send button tooltip only.
- **Research:** shown in the empty state for the selected mode's needs.
- **Documents:** see 7.3.

No status text inside the composer's toolbar (the bug fixed last round).

### 7.3 Documents

- Status badge for `awaiting_key`: amber "Waiting for embedding key".
- Banner above the list when the KB has `awaiting_key` documents:
  - not ready: "3 documents are waiting for an embedding key · Add key"
  - ready: "3 documents are waiting · Start processing" → `process-pending`.
- Row action **Process** on `awaiting_key` rows (when ready) and **Retry** on
  `failed` rows → `POST /documents/:id/process`.
- Status polling already runs while anything is `pending`/`processing`.

### 7.4 Research engine dropdown

Lists all four engines. Unavailable ones are disabled with "Add key in
Settings" or "Not set up on this server". If the saved choice becomes
unavailable, it falls back to Auto.

## 8. Errors and messages

| Situation | Where it shows |
|---|---|
| Missing key for an action | Checklist card + send tooltip; API `400` with the short message |
| Embedding key rejected during processing | Document row: "Embedding key was rejected" |
| Search key rejected | Research answer/report error: "Tavily rejected your key" |
| Test failed | Inline under the field, short message |

Provider error bodies are never shown or logged verbatim when they could
contain a key (existing `transportErr` redaction extends to embeddings).

## 9. Testing

- Go unit: readiness rules table; `WithUserKeys` attaches nothing from `.env`
  (set every env key, assert none is used); embedding with no key returns
  `ErrNoEmbeddingKey`; upload without key → `awaiting_key`, no processing call;
  process from each status (`awaiting_key`/`failed` ok, others `409`);
  process-pending counts; startup marks `processing` as failed; search registry
  built per user with availability reasons; settings save/remove/test for each
  new key; test never echoes a provider body; deprecated env warning.
- Frontend (vitest): checklist shows only missing items; dropdown disabled
  reasons; documents banner states.
- Live: fresh user with no keys → upload waits → add embedding key → Start
  processing → ready → chat blocked until model key → chat works → research
  blocked until search key → Brave/Tavily works. Server started with every old
  key still in `.env` → warnings logged, nothing uses them.

## 10. Rollout notes for the README

- After upgrading, every user (including the admin) adds keys in Settings.
  Existing indexed documents keep working: same model, same vectors.
- Remove the old key lines from `.env`.
- Changing `JWT_SECRET` wipes saved keys' readability.

## 11. Calls I made (check these)

1. The deployment fixes the embedding model; users only supply the key.
2. The Embeddings key is its own field, even if it is the same OpenAI key as
   the Model providers section (the user asked for a separate section).
3. Server Ollama counts as a model for chat and quick research; deep research
   keeps the personal-only rule.
4. SearXNG stays a deployment setting and counts as a search engine for all.
5. Quick research now requires login.
6. Processing starts on a click (single or "Start processing" for all), not
   automatically when the key is saved.
7. Model-based indexing helpers are skipped, not failed, without a model key.
8. Search key tests spend one real query.
9. Startup marks stuck `pending` and `processing` documents as failed so they
   can be retried.
10. `auto` embedding provider now means OpenAI, so existing deployments keep
    their model; Ollama-embedding deployments must say so explicitly.
11. New `EMBEDDING_REQUIRES_KEY=false` for keyless `openai-compatible` servers.
12. The synchronous eval endpoints are gated like eval jobs.
13. Settings' "Providers" section is renamed "Model providers".
