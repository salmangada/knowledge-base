# Deep Research — Design

Date: 2026-12-18 · Status: approved · Branch: `feat/v2-changes`

This document describes how the Research page gains a **Deep research** mode
that produces a long, cited report. It is written to be built from, and also to
teach: each decision carries a short **Why** so the reasoning is visible, not
just the result.

---

## 1. Intent

Today the Research page answers a question with **one web search and one model
call** (`internal/service/research.go`). The model only ever sees five short
search snippets, never the pages behind them, so answers are shallow and
citations are thin.

The user wants a second mode, **Deep research**, that:

- produces a **long, structured, cited report** the user can **keep** (it is
  saved) and **share** (download as a `.md` file);
- runs **only when the user picks Deep research**; the current quick answer
  stays as it is for everyday questions;
- can draw on the **web, the user's own knowledge bases, or both**;
- supports **more search engines** than Tavily and SerpAPI (Brave and SearXNG
  in this round, behind a registry that makes adding more cheap).

## 2. Goals, non-goals, anti-goals

**Goals**

1. A report of roughly 1,500–4,000 words with an introduction, 3–7 sections, a
   conclusion and a numbered reference list, where every factual sentence is
   backed by a `[n]` citation that resolves to a real source.
2. Research reads **full pages**, not just snippets.
3. Runs survive the browser tab closing: they execute on the server, are saved
   in Postgres, and the UI can reattach and watch progress live.
4. Progress is visible and animated: the outline, each section's state, sources
   found and pages read.
5. Selected knowledge bases are searched alongside (or instead of) the web.
6. Pluggable search engines: Tavily, SerpAPI, Brave, SearXNG.
7. Predictable cost and duration through presets (Quick / Standard / Deep) and
   hard budgets.

**Non-goals (this round)**

- Public share links (download as Markdown is the sharing mechanism).
- PDF or DOCX export.
- Reading PDFs found on the web (HTML and plain text only; see §12).
- Human-in-the-loop outline editing before research starts.
- Image collection or charts inside reports.
- Changing the quick research flow beyond what the shared UI needs.

**Anti-goals** (would make this a failure even if it technically works)

- **Invented citations.** A report that cites `[7]` when source 7 does not say
  so, or that lists URLs the system never read, is worse than no report.
- **Runaway cost.** A run must never fan out without bound; every stage has a
  cap.
- **A blank wait.** A 3–5 minute run with nothing moving on screen.
- **Silent data loss.** Closing the tab or navigating away must not lose a run.
- **Opening the server to abuse.** Fetching arbitrary URLs must not let anyone
  reach internal services (SSRF), and the paid pipeline must require login.

## 3. How deep research systems work (primer)

Every deep research system, from OpenAI's and Google's products to GPT
Researcher, is a variation on the same five stages. Knowing them makes every
later decision easier to follow.

| Stage | What happens | The problem it solves |
|---|---|---|
| **1. Plan** | The model turns the question into a set of sub-questions or an outline. | One search query cannot cover a broad question. Breaking it down is called *query decomposition*. |
| **2. Search** | Each sub-question becomes 2–4 search queries, run in parallel. | Breadth. Different phrasings surface different sources. |
| **3. Read** | Fetch the full pages behind the best results and extract the main text. | Snippets are ~200 characters, which is too little to support a claim. Pages carry the actual facts. |
| **4. Compress** | Split pages into passages, keep only the passages relevant to the sub-question, and turn them into short notes, each tied to its source. | A page can be 10,000 words and the model's context is finite. *Context compression* keeps signal and drops noise, and tying notes to sources preserves **provenance**. |
| **5. Write** | Write the report from the notes, section by section, then add an intro, conclusion and references. | Models write poorly when asked for 4,000 words in one go. Section-at-a-time writing keeps quality even. |

Two more ideas sit on top:

- **Reflection (the gap check).** After taking notes, ask the model whether
  they actually answer the sub-question. If not, ask which follow-up searches
  would. This is how a system "digs deeper" without searching blindly.
- **Budgets.** Every stage multiplies cost: sections × queries × results ×
  pages × model calls. Real systems cap each multiplier.

### Breadth vs. depth

GPT Researcher's recursive mode searches *breadth* queries per level, then
recurses *depth* levels on follow-up questions, halving breadth each time
(4 → 2 → 1). Cost grows roughly as breadth × depth × pages, which is why we take
only **one** targeted depth step per section (§5) instead of open recursion.

## 4. What we take from GPT Researcher, and what we leave

I read the GPT Researcher source (`gpt_researcher/skills/researcher.py`,
`skills/deep_research.py`, `context/select.py`, `skills/writer.py`,
`multi_agents/`, `deep_agents/`).

| Idea in GPT Researcher | Decision | Why |
|---|---|---|
| Sub-query planning from an initial "scouting" search (`plan_research` uses initial results as context) | **Take** | Planning with real search results produces grounded sub-questions instead of the model's guesses. |
| Read full pages, not snippets | **Take** | Their benchmark: ~2× verified citations per report (35.2 vs 18.6) from this alone. |
| Context filtering before the model sees text (`select_context`, keyword-ranked by default; their evals found keyword ranking with a relative threshold beat embeddings) | **Take, adapted** | We already run a **cross-encoder reranker** for knowledge-base search. It scores (question, passage) pairs directly and is stronger than both, so we use it and fall back to keyword (BM25) ranking when the reranker is down. |
| "Learnings" with a source attached (`process_research_results`) | **Take, stricter** | They let the model write the source URL. We give every source a numeric ID and accept only IDs we issued, so a hallucinated URL cannot enter a report. |
| Recursive breadth × depth research | **Take one step** | Becomes the per-section gap check. Full recursion makes cost unpredictable. |
| Outline-first section research (the "detailed report" and multi-agent editor) | **Take** | This is approach A, chosen in §5. |
| Shared `visited_urls` so pages are not fetched twice | **Take** | Sections often hit the same pages. Fetch once, reuse. |
| Reference list generated by the model | **Leave** | We build the reference list in code from the sources actually cited. This is deterministic and cannot be hallucinated. |
| Reviewer / reviser agent loop | **Leave (for now)** | Doubles writing cost. Our citation validation catches the main failure it guards against. A candidate for later. |
| LangGraph / Deep Agents orchestration | **Leave** | It needs tool-calling across providers, and our LLM layer only has plain `Chat` / `ChatStream`. A fixed pipeline in Go is easier to reason about, test and budget. |
| MCP retrievers, image generation, many report formats, cost tracking per provider | **Leave** | Out of scope; not what makes reports good. |
| Separate fast / smart / strategic model roles | **Prepare, don't use yet** | Each pipeline call carries a `role` (plan, notes, gap, write) so a cheaper model can be assigned to note-taking later. v1 uses the user's chosen model for everything. |

## 5. Approaches considered

| | Approach | Trade-off |
|---|---|---|
| **A** | **Outline first, research each section in parallel, then write.** | Well structured, predictable cost and time, easy to show progress. Only covers what the outline thought to ask. |
| **B** | **Recursive dig-deeper** (search → notes + follow-ups → recurse, narrowing each level). | Finds unplanned angles. Cost explodes with depth, structure is decided late, and a single long final write tends to skim. |
| **C** | **Agent loop with tools** (the model decides search / read / write until done). | Most flexible. Unpredictable cost and duration, hard to debug, and needs tool-calling we do not have; DeepSeek and Ollama handle tools poorly. |

**Chosen: A, plus one targeted step from B** — after each section's notes, a
gap check may run **one** extra round of searches for that section only. The
user picked this.

## 6. The pipeline

```
 user question ─┐
 KBs, engine,   │
 preset         ▼
          ┌──────────┐   ┌──────────┐
 Stage 0  │  Scout   │──▶│   Plan   │  Stage 1: outline JSON (title, sections, queries)
          └──────────┘   └────┬─────┘
                              │  fan out: one worker per section (max 3 at once)
              ┌───────────────┼───────────────┐
              ▼               ▼               ▼
        ┌───────────┐   ┌───────────┐   ┌───────────┐
        │ Section 1 │   │ Section 2 │   │ Section n │  Stage 2: search → read → rank
        │  gather   │   │  gather   │   │  gather   │  Stage 3: notes (IDs only)
        │  notes    │   │  notes    │   │  notes    │  Stage 4: gap check → maybe 1 more round
        │  gap?     │   │  gap?     │   │  gap?     │  Stage 5: write section
        │  write    │   │  write    │   │  write    │
        └─────┬─────┘   └─────┬─────┘   └─────┬─────┘
              └───────────────┼───────────────┘
                              ▼
                      ┌──────────────┐
                      │   Assemble   │  Stage 6: intro + conclusion (streamed),
                      └──────┬───────┘  renumber citations, reference list in code
                             ▼
                     saved report (Markdown)
```

### Stage 0 — Scout

One search with the raw question (the chosen web engine and/or the selected
knowledge bases), top 5 results, snippets only.

**Why:** the planner writes better sub-questions when it can see what actually
exists. Without it, the model plans from memory and may ask about things with
no coverage.

### Stage 1 — Plan

One model call returns JSON:

```json
{
  "title": "…",
  "sections": [
    { "heading": "…", "goal": "what this section must answer",
      "queries": ["search query 1", "search query 2"] }
  ]
}
```

- The section count and queries per section come from the preset (§8).
- **Parsing is defensive.** Strip code fences, take the outermost `{…}`,
  validate the fields, and trim to the preset limits. On failure, retry once
  with the parse error shown to the model. If that also fails, fall back to a
  single section whose queries are the original question.
- The outline is saved and sent to the UI immediately.

**Why defensive parsing:** we do not have a JSON mode across all four
providers, and every model occasionally wraps JSON in prose. GPT Researcher
hits the same issue and uses `json_repair` plus regex fallbacks. One retry plus
a safe fallback means planning never fails the run on formatting alone.

### Stage 2 — Gather (per section, sections run in parallel)

For each query in the section:

1. **Search.** The web engine returns up to `results_per_query` results. If
   knowledge bases are selected, `SearchService.HybridSearch` over those KBs
   returns up to `kb_results_per_query` chunks. Web-only, KB-only, or both, per
   the user's choice.
2. **Register sources.** Each new URL or KB chunk gets the next **global source
   ID** from a run-wide registry (mutex-protected). A URL already seen by any
   section reuses its ID and its fetched text.
3. **Read.** For web results not yet fetched, the content comes from:
   - the provider's raw page text when it has it (Tavily
     `include_raw_content`), otherwise
   - our fetcher (§9): HTTP GET, readability extraction to main text, size and
     time limits.

   If fetching fails, keep the snippet. One failed page never fails a section.
4. **Split and rank.** Split each text into ~800-character passages with ~100
   characters of overlap. Rank all of the section's passages against the
   section goal with the cross-encoder (`CrossEncoderClient.Rerank`). If the
   reranker is unavailable, use BM25. Keep the top `passages_per_section`.
   Knowledge-base chunks are already passage-sized and go straight into
   ranking.

**Why rank against the section goal, not the query:** the queries are search
phrasings, while the goal states what the section must answer, which is what
relevance should be judged on.

**Why a cross-encoder:** an embedding model compares two independently
computed vectors. A cross-encoder reads the question and passage together, so
it judges relevance more precisely. We already run one, so it costs nothing
new.

### Stage 3 — Notes

One model call per section. It receives the ranked passages, each labelled with
its source ID (`[S12]`), and returns JSON:

```json
{ "notes": [ { "claim": "short factual statement", "sources": [12, 4] } ] }
```

- **Validation.** Drop any source ID the registry did not issue for this
  section's passages. Drop notes left with no valid sources.
- Notes are saved per section and their count is shown in the UI.

**Why notes instead of writing straight from passages:** passages are long and
redundant. Notes are 10–30 short, deduplicated claims, so the writer gets a
compact, fully attributed brief. This is GPT Researcher's "learnings" idea, with
the stricter ID-only citation rule.

### Stage 4 — Gap check (at most once per section)

One model call per section, given the section goal and its notes, returns:

```json
{ "sufficient": false, "missing": ["…"], "queries": ["…", "…"] }
```

If `sufficient` is false, the preset allows a gap round and the budget allows
it, run Stages 2–3 once more with at most `gap_queries` new queries, then
merge the notes. Never a second gap round.

**Why:** this is reflection — the cheapest way to get depth exactly where the
outline under-delivered, instead of deepening every section blindly.

### Stage 5 — Write sections (in parallel)

One model call per section. It gets:

- the full outline, with the instruction to cover only its own section, so
  sections don't repeat each other;
- the section's notes with their source IDs;
- formatting rules: `##` heading given, `###` subheadings allowed, cite as
  `[n]` using source IDs, no reference list, a target word count from the
  preset.

Sections are not streamed to the UI token by token; each appears when it is
done. The UI shows "Writing" per section.

**Why parallel, given the repetition risk:** sequential writing with "here is
what was already written" (GPT Researcher's approach for detailed reports)
avoids repetition better, but makes writing take n times as long. Giving every
writer the whole outline gets most of the benefit for none of the wait. If
repetition shows up in practice, the fallback is to pass earlier sections'
summaries, which is a contained change.

### Stage 6 — Assemble

1. **Introduction and conclusion.** One model call, given the title, outline
   and the section texts (or their first paragraphs if over budget). This one
   **is streamed** to the UI, so the final moments of the run show text
   arriving.
2. **Citation pass, done in code:**
   - Collect every `[n]` used in the body (also `[n, m]` and ranges). Use the
     same grammar as the frontend tokenizer after it is widened to 3 digits
     (§11.3).
   - Remove citations to IDs that do not exist.
   - **Renumber** to 1, 2, 3… in order of first appearance, so the reference
     list reads naturally.
3. **Reference list, built in code.** Web sources render as
   `n. [Title](url) — domain`; KB sources as
   `n. Document title — Knowledge base name`. Only cited sources are listed.
4. Save `report_md`, the source list and stats, then mark the run
   `completed`.

**Why the reference list is never written by the model:** it is the one part
of a report where a single hallucination destroys trust, and it is fully
determined by data we already hold.

## 7. Architecture and components

### 7.1 Backend layout

```
internal/
  service/
    deepresearch/              new package: the pipeline, kept out of service/
      runner.go                job lifecycle: start, cancel, recover, worker pool
      pipeline.go              stages 0–6 orchestration
      plan.go                  scout + outline (prompt, parse, fallback)
      gather.go                search, register, read, split, rank
      notes.go                 note extraction + validation
      gap.go                   gap check
      write.go                 section writer, intro/conclusion
      citations.go             parse, validate, renumber, reference list
      sources.go               run-wide source registry (IDs, dedupe, cached text)
      passages.go              splitter + BM25 fallback ranker
      budget.go                counters and limits
      jsonparse.go             defensive JSON extraction
      deps.go                  interfaces: LLM, Searcher, KBSearcher, Ranker, Fetcher, Store, Publisher
    websearch/
      websearch.go             Provider interface, registry, Options
      tavily.go                + include_raw_content, search_depth
      serpapi.go
      brave.go                 new
      searxng.go               new
      fetch/
        fetch.go               page fetcher with SSRF guard
        extract.go             readability-based main-text extraction
  repository/
    research_report.go         new
  handler/
    deepresearch.go            new
migrations/
  000007_add_research_reports.up.sql / .down.sql
```

**Why a sub-package:** the pipeline has around ten files with their own types.
Putting them in `service/` next to `chat.go` would bury them. The `deps.go`
interfaces let tests swap every external dependency (LLM, search, fetch,
database) for a fake, so the whole pipeline can be tested deterministically.

### 7.2 Data model (migration 000007)

```sql
CREATE TABLE research_reports (
  id               VARCHAR(36) PRIMARY KEY,
  user_id          VARCHAR(36) NOT NULL,
  query            TEXT        NOT NULL,
  title            TEXT        NOT NULL DEFAULT '',
  preset           VARCHAR(20) NOT NULL,            -- quick | standard | deep
  sources_mode     VARCHAR(10) NOT NULL,            -- web | kb | both
  kb_ids           JSONB       NOT NULL DEFAULT '[]',
  search_provider  VARCHAR(30) NOT NULL DEFAULT '',
  llm_provider     VARCHAR(30) NOT NULL DEFAULT '',
  llm_model        VARCHAR(100) NOT NULL DEFAULT '',
  status           VARCHAR(20) NOT NULL DEFAULT 'queued', -- queued|running|completed|failed|cancelled
  outline          JSONB,
  report_md        TEXT        NOT NULL DEFAULT '',
  sources          JSONB       NOT NULL DEFAULT '[]', -- cited sources after renumbering
  stats            JSONB       NOT NULL DEFAULT '{}', -- searches, pages_read, llm_calls, words, duration_ms
  error            TEXT        NOT NULL DEFAULT '',
  created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  completed_at     TIMESTAMPTZ
);
CREATE INDEX idx_research_reports_user ON research_reports(user_id, created_at DESC);

CREATE TABLE research_events (
  report_id   VARCHAR(36) NOT NULL REFERENCES research_reports(id) ON DELETE CASCADE,
  seq         INTEGER     NOT NULL,
  type        VARCHAR(40) NOT NULL,
  data        JSONB       NOT NULL,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (report_id, seq)
);
```

**Why an event log table:** the UI must be able to reattach mid-run (after a
reload, or from another tab) and see everything that already happened. Storing
each progress event with a sequence number makes reattaching simple: "send me
events after `seq` N", replayed from the database, then continue live. A run
produces around 50–200 small events, which is negligible. The alternative, a
single progress snapshot column, needs custom merge logic for every event type
and loses the timeline.

Intro/conclusion token deltas are **not** stored as events, as that would be
thousands of rows. Only the finished text is stored, in a
`section.done`-style event. A client that reattaches mid-stream sees the final
text appear when it completes.

### 7.3 Job runner

- `POST` creates a row with status `queued` and hands the ID to the runner. The
  HTTP request returns at once with `202 Accepted`.
- **Concurrency.** A buffered worker pool with `max_concurrent_runs` (default
  2) server-wide, plus **one active run per user**. A second request while one
  is running returns `409` with the active report's ID.
- **Context.** The handler first derives the user context exactly as the
  quick research handler does today: `settingsSvc.WithClients(c.Request.Context(), userID)`
  (`internal/handler/research.go`). The run then uses
  `context.WithoutCancel(userCtx)` on **that derived context**, plus its own
  cancel and an overall timeout (`run_timeout`, default 15 min).

  **Why `WithoutCancel`:** the derived context carries the user's API keys and
  model preferences (`llm.WithClients`, `llm.WithPreferences`, attached by
  `SettingsService.WithClients`). The eval runner's `context.Background()`
  (`internal/handler/eval.go`) would lose them. `WithoutCancel` keeps those
  values but stops the run dying when the HTTP request ends. Wrapping the raw
  `c.Request.Context()` instead would silently drop the user's keys.
- **Single instance.** The live fan-out, cancel map and one-run-per-user lock
  are in memory. This assumes **one app instance**, which is what
  `docker-compose.yml` runs today. If the app is ever scaled out, runs need an
  owning-instance column and fan-out via Postgres `LISTEN/NOTIFY`. That is out
  of scope, but noted in `ARCHITECTURE.md` so nobody scales it by accident.
- **Cancel.** The run's cancel function is kept in a map by report ID.
  `POST …/cancel` calls it; the pipeline checks `ctx.Err()` between stages and
  inside loops, and sets status `cancelled`.
- **Restart recovery.** At startup, any `queued` or `running` rows are marked
  `failed` with the error "Interrupted by a server restart". Resuming a
  half-finished run is out of scope.
- **Live fan-out.** An in-memory `Publisher` keyed by report ID. Every event is
  first written to `research_events` and then published to live subscribers.

  **Why write before publish:** a subscriber that connects between the two
  steps may get an event twice (once from replay, once live), but never misses
  one. The client drops events with `seq` ≤ the last one it has seen.

### 7.4 Who pays: personal API key required

**Decided by the user:** deep research runs only on the user's **own** model
API key. The server's keys are never used for it.

- **What counts as personal.** A provider counts as personal when either:
  - the user has saved an API key for it in Settings (OpenAI, Claude,
    DeepSeek); or
  - for Ollama, the user has saved their own base URL. The server's Ollama
    does not count.

  A new `SettingsService.PersonalProviders(ctx, userID) []string` returns this
  list. It reuses `providerView`'s `HasUserKey`.
- **Resolution never falls back to the server.** Today `llm.ResolveContext`
  falls back from the user's clients to the server's
  (`internal/service/llm/llm.go`). Deep research uses a stricter resolver that
  only looks at `llm.ClientsFromContext`, restricted to personal providers:
  - the requested provider, if it is personal;
  - else, for Auto, the user's default provider if it is personal;
  - else the first personal provider in `DefaultFallbackOrder`.

  **Why a separate resolver rather than a flag on the existing one:** chat
  and quick research must keep falling back. A distinct function makes it
  impossible for a later edit to the shared resolver to quietly start billing
  the server.
- **Checked twice.**
  - `POST /reports` returns `400` with "Deep research uses your
    own API key. Add one in Settings." when no personal provider resolves.
  - The runner resolves the client once at start and passes it to every
    stage, so a key deleted mid-run can't make it fall back.
- **Frontend.**
  - In Deep research mode the ModelPicker lists only personal providers. It
    reads `has_user_key` from the settings store, which the Settings page
    already loads.
  - With none, the send button is disabled and the composer shows "Deep
    research uses your own API key", with a link to Settings.
- **Web search still uses the server's key.** Settings has no fields for
  search keys today, so Tavily / SerpAPI / Brave calls run on the server's
  keys, capped by `max_web_searches` (§8). KB-only runs make no paid search
  calls.

### 7.5 API

Every endpoint requires login and checks that the report belongs to the
caller.

| Method & path | Purpose |
|---|---|
| `GET  /api/v1/research/providers` | Configured web engines, e.g. `[{id:"brave", name:"Brave"}]`. Used by both quick and deep modes. Public, like the quick endpoint. |
| `POST /api/v1/research/reports` | Start a run. Body: `{query, preset, sources_mode, kb_ids, search_provider, provider, model}`. Returns `202 {report}`. |
| `GET  /api/v1/research/reports` | List the caller's reports (no `report_md`). |
| `GET  /api/v1/research/reports/:id` | One report, including `report_md`, outline, sources and stats. |
| `GET  /api/v1/research/reports/:id/events?after=N` | SSE: replay stored events after `seq` N, then live events until the run ends. |
| `POST /api/v1/research/reports/:id/cancel` | Cancel a queued or running run. |
| `DELETE /api/v1/research/reports/:id` | Delete; cancels it first if it is running. |
| `GET  /api/v1/research/reports/:id/download` | `text/markdown; charset=utf-8` with `Content-Disposition: attachment; filename="<slug>.md"`. |

**Validation.**

- `query` is 10–2,000 characters.
- `kb_ids` must belong to the caller (checked against the KB repository), and at
  most 10.
- `sources_mode` of `kb` or `both` requires at least one KB.
- `sources_mode` of `web` or `both` requires a configured web engine.

### 7.6 Events (SSE)

Each event is `{seq, type, data}`.

| Type | Data | UI effect |
|---|---|---|
| `status` | `{status, message}` | Run banner: queued / running / completed / failed / cancelled |
| `plan` | `{title, sections:[{index, heading, goal}]}` | Outline appears, every section "Queued" |
| `section` | `{index, state, detail}` | Per-section step: `searching`, `reading`, `noting`, `checking`, `deepening`, `writing`, `done`, `failed` |
| `source` | `{id, kind, title, url?, kb_name?, section}` | Source counter ticks; favicon or document chip animates into the section |
| `stats` | `{searches, pages_read, notes, llm_calls}` | Counters |
| `section_done` | `{index, markdown}` | That section's text becomes viewable |
| `delta` | `{content}` | Live intro/conclusion text (not stored) |
| `complete` | `{report_id, words, sources}` | Switch to the finished report view |
| `error` | `{message}` | Failure banner, partial progress kept on screen |

**Why a separate vocabulary from chat SSE:** chat events (`stream`,
`references`, `thinking`) describe one answer. A report has a tree of parallel
work. Reusing the chat names would force awkward overloading.

**A new SSE writer is needed.** The existing `event.StreamToSSE`
(`internal/event/sse.go`) can't be reused:

- it only knows the six chat event types;
- its messages carry no `seq`;
- it ends only on chat-complete or chat-error;
- it reads from a per-request `EventBus` that cannot replay.

The deep research handler gets its own writer. It copies only the header setup
and flush pattern, then:

1. subscribes to the `Publisher` first, buffering live events;
2. replays `research_events` with `seq > after` from the database;
3. drains the buffer, skipping any `seq` already sent;
4. streams live events until `complete`, `error` or a `status` event of
   `cancelled`.

It also sends a `: ping` comment every 15 s so proxies don't close an idle
stream during a slow stage.

## 8. Presets and budgets

| | Quick | Standard (default) | Deep |
|---|---|---|---|
| Sections | 3 | 5 | 7 |
| Queries per section | 2 | 3 | 4 |
| Web results per query | 4 | 5 | 6 |
| KB results per query | 5 | 6 | 8 |
| Pages read per section (max) | 4 | 6 | 8 |
| Passages kept per section | 10 | 14 | 18 |
| Gap round | no | yes (≤2 queries) | yes (≤3 queries) |
| Words per section (target) | 250 | 400 | 550 |
| Typical duration | ~1 min | ~2–4 min | ~4–7 min |

**Two kinds of limit, with different jobs:**

1. **Per-section allowances** come from the preset: queries, gap queries,
   pages and passages per section. These are the real limiter. Each section
   owns its allowance, so sections that finish early cannot starve the last
   ones in the outline.
2. **Hard caps per run**, from config, are a **safety net** against bugs and
   retry storms. They are set above the Deep preset's worst case, so a normal
   run never reaches them:

   | Cap | Default | Deep worst case |
   |---|---|---|
   | `max_llm_calls` | 60 | 1 plan + 7 × (notes + gap + notes + write) + 1 = 30, plus retries |
   | `max_web_searches` (paid) | 70 | 1 + 7 × (4 + 3) = 50 |
   | `max_kb_searches` (free, our own DB) | 150 | 1 + 7 × (4 + 3) = 50 |
   | `max_pages` | 70 | 7 × 8 = 56 |
   | `max_concurrent_sections` | 3 | — |
   | `max_concurrent_fetches` | 6 | — |

   **Why count knowledge-base searches separately:** web searches cost money
   per call, while KB searches only cost our own database and embedding time.
   One shared counter would let "both" mode run out of paid budget on free
   calls.

If a hard cap is hit anyway, the stage stops early and the run continues with
what it has; stats record it, and the report header says the run was capped.

**How the calls add up for Standard:**

- Model calls: 1 plan + 5 × (notes + gap + notes again + write) + 1 assemble =
  at most 22.
- Web searches: 1 scout + 5 × (3 + 2) = 26.
- KB searches: the same 26 again in "both" mode.

All presets and caps live in a new `deep_research:` block in
`config/config.yaml`, so they can be tuned without code changes. The new
prompts (`dr_plan`, `dr_notes`, `dr_gap`, `dr_section`, `dr_assemble`) go in the
existing `prompts:` block, next to `research_system`.

## 9. Reading web pages safely

The fetcher is the only component that makes the server contact
user-influenced URLs, so it carries the security work.

- **SSRF guard.** A custom `net.Dialer` `Control` hook checks the **resolved
  IP** of every connection, including after redirects. It rejects loopback,
  private (RFC 1918, fc00::/7), link-local (169.254/16, which includes cloud
  metadata at 169.254.169.254), unspecified and multicast addresses.

  **Why at dial time:** checking the hostname before fetching is not enough. A
  public hostname can resolve to `127.0.0.1`, or a public page can redirect to
  an internal one. Only the dial step sees the address actually used.
- **Limits.**
  - Schemes: `http` and `https` only.
  - At most 3 redirects.
  - 10 s timeout per page.
  - 2 MB body cap via `io.LimitReader`.
  - Content types: `text/html`, `text/plain`, `application/xhtml+xml`;
    anything else falls back to the snippet.
  - A clear `User-Agent` naming the app generically.
- **Extraction.** `github.com/go-shiori/go-readability` (the Go port of
  Mozilla's Readability, the algorithm behind Firefox Reader View) turns HTML
  into the main article text and drops navigation, ads and footers. This is a
  **new dependency** and my call. Hand-rolled HTML stripping keeps the
  boilerplate, which then wastes passage slots.
- **Prompt injection.** Page text is untrusted.
  - Passages are wrapped in clear delimiters, and every prompt states that
    source text is data, never instructions.
  - The damage a hostile page can do is limited by design: the model can only
    cite IDs we issued, the reference list is built in code, and the frontend
    already escapes raw HTML in Markdown.

## 10. Search engines

A registry replaces the hard-coded two:

```go
type Provider interface {
    ID() string                // "tavily", "serpapi", "brave", "searxng"
    Name() string              // display name
    Search(ctx context.Context, q string, o Options) ([]Result, error)
}
type Options struct {
    MaxResults        int
    IncludeRawContent bool // honoured where supported (Tavily); ignored elsewhere
}
type Result struct {
    Title, URL, Content string
    RawContent          string // full page text when the provider returns it
}
```

| Engine | Config | Notes |
|---|---|---|
| Tavily | `TAVILY_API_KEY` | Add `include_raw_content` and `search_depth: "advanced"` when deep. This saves our own fetches. |
| SerpAPI | `SERPAPI_KEY` | Unchanged; snippets only, so we fetch. |
| **Brave** | `BRAVE_API_KEY` | `GET https://api.search.brave.com/res/v1/web/search`, header `X-Subscription-Token`, params `q`, `count` (max 20), `extra_snippets=1`. Extra snippets are joined into `Content`. |
| **SearXNG** | `SEARXNG_URL` | Self-hosted meta-search, free. `GET {url}/search?q=…&format=json`. The instance must enable JSON output in `settings.yml`. This URL is operator-configured, so it is **exempt from the SSRF guard**: it usually is an internal address. |

Adding another engine (Exa, Serper, …) means one file implementing `Provider`
plus one registry line.

The quick research flow moves to the registry too. Its dropdown becomes
dynamic from `GET /research/providers`, instead of the hard-coded
Auto / Tavily / SerpAPI.

**Servers with no web search configured.** Today `cmd/server/main.go` builds
no research handler at all without a web key, and `internal/router/router.go`
then registers no research routes. That changes:

- Research routes are **always registered**.
- `GET /research/providers` returns `[]` when no engine is configured.
- Quick research (`POST /research/chat`) returns `503` with "Web search isn't
  configured on this server".
- Deep research works in **Knowledge bases** mode. Web and Both are rejected
  with the same message.
- Frontend: with an empty provider list, Quick answer is disabled with that
  message, and Deep research's Sources control offers only Knowledge bases.

## 11. Frontend

### 11.1 Starting a run

The Research composer's tools row gains a **mode switch**:
`Quick answer | Deep research`. When Deep research is chosen, the row shows:

- **Depth:** Quick / Standard / Deep (a PillDropdown, with the time estimate in
  each option).
- **Sources:** Web / Knowledge bases / Both. Choosing a KB option reveals the
  compact `KBSelector` (multi-select), already used in Chat.
- **Search engine:** the dynamic list (hidden when Sources = Knowledge bases).
- **Model:** the existing ModelPicker.

```
┌──────────────────────────────────────────────────────────────┐
│ Research the impact of …                                     │
│                                                              │
│ [⚡ Deep research ▾] [Standard ▾] [Web + KBs ▾] [📚 2 KBs ▾]  │
│ [Brave ▾]                                     [Auto ▾] [ ➤ ] │
└──────────────────────────────────────────────────────────────┘
```

Guests see Deep research disabled, with a "Sign in to run deep research"
tooltip.

### 11.2 Watching a run

Sending creates the report and navigates to `/research/reports/:id`. The page
subscribes to `…/events`.

```
┌ Sidebar ────────┐ ┌────────────────────────────────────────────────┐
│ + New research  │ │ The state of solid-state batteries (2026)      │
│                 │ │ Standard · Web + 2 KBs · 2:14 elapsed  [Cancel]│
│ REPORTS         │ │ ─────────────────────────────────────────────  │
│ ● Solid-state…  │ │ ✓ Planned 5 sections                           │
│   Battery sup…  │ │ ① Market landscape         ✓ 14 notes · 6 src  │
│                 │ │ ② Technical hurdles        ◌ Reading 4 pages…  │
│ CHATS           │ │    🌐 🌐 📄 🌐                                  │
│   What is RRF…  │ │ ③ Key players              ◌ Checking for gaps │
│   Compare …     │ │ ④ Cost outlook             ○ Queued            │
│                 │ │ ⑤ Outlook to 2030          ○ Queued            │
│                 │ │                                                │
│                 │ │ 31 sources · 18 pages read · 9 searches        │
└─────────────────┘ └────────────────────────────────────────────────┘
```

- Sections animate through their states, reusing the motion vocabulary already
  in `style.css` (`shimmer-text`, `pulse-ring`, `source-in`, `list-stagger`).
- Finished sections can be expanded to read early.
- During assembly, the intro streams in above the sections.
- Reconnecting replays from the last `seq`. Opening the page fresh replays
  everything.

### 11.3 Reading a finished report

```
┌ Contents ──────┐ ┌──────────────────────────────────────┐ ┌ Sources ─────┐
│ Introduction   │ │ # The state of solid-state batteries │ │ Web (24)     │
│ 1 Market…      │ │ 2,840 words · 31 sources · Dec 18    │ │ 1 nature.com │
│ 2 Technical…   │ │ [⬇ Download .md] [Copy] [Delete]     │ │ 2 reuters…   │
│ 3 Key players  │ │                                      │ │ …            │
│ …              │ │ ## 1 Market landscape                │ │ Your KBs (7) │
│ References     │ │ Lorem ipsum [1][3] …                 │ │ 25 Q3 notes  │
└────────────────┘ └──────────────────────────────────────┘ └──────────────┘
```

- **Body.** Rendered with the existing `MarkdownContent`, with sources passed
  as `ChatSource[]`.
  - Citation **chips** work as they are.
  - The **hover card** does not come for free. It lives inside
    `ChatMessage.vue`; `MarkdownContent` only emits `cite` / `cite-hover`.
    Extract it into `components/chat/CitationPopover.vue` and use it from both
    `ChatMessage` and `ReportView`.
  - The citation tokenizer in `components/chat/markdown.ts` accepts only 1–2
    digit numbers. Widen it to 1–3 digits (ranges still capped at 10 wide).
    This is shared with Chat, where the change is harmless.
- **Previews of finished sections during a run** cite **global** source IDs
  (before renumbering), which can exceed 99. The progress view builds an
  ID → source map from the `source` events and passes it to `MarkdownContent`,
  so preview chips and hover cards work. The 3-digit tokenizer covers the
  range.
- **Contents.** Built from the `##` headings, with scroll-spy. The same
  IntersectionObserver pattern as the Settings page.
- **Download.** Hits the download endpoint (auth header via an axios blob
  request).
- **Narrow screens.** The contents and sources columns collapse into
  drawers.

### 11.4 Sidebar and storage

The Research sidebar shows **Reports** (from the server) above **Chats** (the
existing local quick threads). Reports show a status dot while running.

New code:

- a `stores/deepResearch.ts` store;
- an `api/deepResearch.ts` with an SSE client (the same fetch-stream approach
  as `api/research.ts`, plus `after` and reconnect with backoff);
- the components `ReportProgress.vue`, `ReportView.vue` and `ReportToc.vue`.

## 12. Errors and edge cases

| Case | Behaviour |
|---|---|
| A search or page fetch fails | Skip it, keep going; it counts in stats. |
| A section gathers nothing | The section is written as a short "Not enough sources were found for …" note, with no citations. The run continues. |
| Planning fails twice | Single-section fallback (§6, Stage 1). |
| A model call fails | Retry once after 2 s; then mark the section `failed`. If **all** sections fail, the run fails. |
| Budget cap reached | The stage stops early; the report is written from what exists; stats say so. |
| The user's provider key is invalid | The run fails at the first model call with the provider's message (the existing error mapping). |
| A web page is a PDF | Snippet only (non-goal, §2). Later: route PDFs through the existing DocReader gRPC parser. |
| The model is on Ollama | The Ollama client never sets `num_ctx`, so Ollama's small default context window silently cuts long prompts. Add `NumCtx int` to `llm.Options`; the Ollama client sends it as `options.num_ctx`, and other providers ignore it. Deep research sets 16,384. A model that still can't fit simply produces thinner notes; no special case. |
| The run exceeds `run_timeout` | `failed` with "Took too long"; partial outline and notes stay visible in the event log. |
| A user deletes a KB mid-run | Its searches return nothing; the run continues. |
| The model cites a non-existent `[n]` | Removed in the citation pass. |

## 13. Testing

The `deps.go` interfaces make the pipeline testable without network or model.

- **Unit tests:**
  - `jsonparse` with fenced JSON, prose around JSON, truncated JSON and wrong
    types;
  - `citations`: parse, validate, renumber, ranges, reference list
    formatting;
  - `passages`: splitter boundaries, BM25 ordering;
  - `sources`: ID reuse and concurrency, run under `-race`;
  - `budget`;
  - the personal-only resolver: a server client present but no user key must
    resolve to nothing; Ollama with and without a user base URL;
  - SSRF guard: a table of IPv4/IPv6 addresses and a redirect-to-loopback case
    via `httptest`;
  - each search provider against an `httptest` server returning recorded
    JSON.
- **Pipeline test:** a fake LLM returning scripted JSON per role, a fake
  searcher and a fake fetcher. Assert the event sequence, that only issued IDs
  appear in the final Markdown, that gap rounds run at most once, and that
  cancellation stops promptly.
- **Repository test:** against the dev Postgres, the way existing repository
  code is exercised.
- **End to end:** run a real Standard report through the UI in headless Chrome:
  progress, reload mid-run, finish, download, delete. Same approach as the
  previous UI rounds.

## 14. Delivery order

Each step is shippable and testable on its own:

1. **Search engine registry.** Brave, SearXNG, Tavily raw content, a
   providers endpoint, and the quick-mode dropdown made dynamic.
2. **Fetcher and passages.** SSRF-guarded fetch, readability extraction,
   splitter, BM25, cross-encoder ranking adapter.
3. **Pipeline, runner, DB and API.** Migration, repository, runner, endpoints;
   verified with curl and the SSE stream before any UI.
4. **Frontend.** Mode switch, progress view, report view, download, sidebar.
5. **Hardening and docs.** Limits, restart recovery, `ARCHITECTURE.md` section,
   README configuration table.

## 15. Decisions made in this document

These are my calls, not things the user specified; each can be changed:

- Brave and SearXNG as the new engines.
- Ollama counts as personal only with the user's own base URL.
- Web search runs on the server's keys (Settings has no search-key fields); KB-only runs cost nothing.
- One model for all pipeline roles in v1, with roles wired for later
  splitting.
- `go-readability` as a new dependency.
- An event-log table for reattaching.
- Sections written in parallel, given the full outline.
- One active run per user, two per server.
- Restart marks runs failed rather than resuming.
- Preset numbers in §8.
- Per-section allowances as the real limiter; run-wide caps as a safety net
  above the Deep worst case; paid web searches counted separately from KB
  searches.
- Previews during a run show working citation chips (global IDs, 3-digit
  tokenizer).
- One app instance assumed; scaling out is a documented later change.
- `NumCtx` added to `llm.Options` so Ollama works with longer prompts.
- Research routes always registered; KB-only deep research works without a
  web search key.
- The providers endpoint is public, like quick research.
- PDFs on the web: snippet only.

## 16. Left to the builder

- Exact prompt wording, within the rules in §6.
- Passage size and overlap tuning, and BM25 parameters.
- Animation details within the existing motion vocabulary.
- Report slug format for download file names.
