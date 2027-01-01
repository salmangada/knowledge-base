<div align="center">

<img src=".github/assets/banner.svg" alt="Knowledge Base: chat with your documents, every answer cited" width="100%">

<p>
  <a href="#how-it-works"><img src="https://img.shields.io/badge/RAG-22c55e?style=for-the-badge" alt="RAG"></a>
  <a href="#deep-research"><img src="https://img.shields.io/badge/Deep_Research-a855f7?style=for-the-badge" alt="Deep Research"></a>
  <a href="#how-it-works"><img src="https://img.shields.io/badge/Hybrid_Search-3b82f6?style=for-the-badge" alt="Hybrid Search"></a>
  <a href="#features"><img src="https://img.shields.io/badge/Citations-f59e0b?style=for-the-badge" alt="Citations"></a>
  <a href="#evaluation"><img src="https://img.shields.io/badge/Evals-ec4899?style=for-the-badge" alt="Evals"></a>
  <a href="#providers"><img src="https://img.shields.io/badge/Multi--LLM-06b6d4?style=for-the-badge" alt="Multi-LLM"></a>
  <a href="#run-fully-local"><img src="https://img.shields.io/badge/Runs_Local-64748b?style=for-the-badge&logo=ollama&logoColor=white" alt="Runs local with Ollama"></a>
</p>

### Upload your documents. Ask in plain language. Get answers that cite the exact passage.

A self-hosted RAG app built with Go and Vue. Bring your own model, or run everything locally with Ollama.

<p>
  <a href="https://github.com/salmangada/knowledge-base/actions/workflows/ci.yml"><img src="https://github.com/salmangada/knowledge-base/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-green" alt="MIT license"></a>
  <img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go 1.26">
  <img src="https://img.shields.io/badge/Vue-3-42b883?logo=vuedotjs&logoColor=white" alt="Vue 3">
  <a href="CONTRIBUTING.md"><img src="https://img.shields.io/badge/PRs-welcome-brightgreen" alt="PRs welcome"></a>
  <a href="https://github.com/salmangada/knowledge-base/stargazers"><img src="https://img.shields.io/github/stars/salmangada/knowledge-base?style=social" alt="GitHub stars"></a>
</p>

[**Quick start**](#quick-start) · [**Features**](#features) · [**How it works**](#how-it-works) · [**Architecture**](ARCHITECTURE.md) · [**Contributing**](CONTRIBUTING.md)

<br>

<img src=".github/assets/screenshots/chat.png" alt="A chat answer with numbered citations, a table and suggested follow-up questions" width="100%">

</div>

## Why Knowledge Base

- **Answers you can check.** Every claim links to the passage it came from.
- **Finds what one search method misses.** Vector, keyword and typo-tolerant search run together and are merged into one ranking.
- **Understands the question first.** A planner decides whether to look something up, summarize a document, compare documents, or ask which one you mean.
- **Handles big, messy files.** Scanned pages are OCR'd, chunks follow headings and tables, and processing picks up where it stopped after a crash.
- **Your models, your keys.** OpenAI, Claude, Gemini, DeepSeek or local Ollama. Keys are stored encrypted, per user.
- **Measured, not guessed.** Built-in retrieval and answer evals, and every pull request must pass a retrieval eval gate.

## Features

<table>
  <tr>
    <td width="50%" valign="top">
      <b>Cited chat</b><br>
      Answers stream in with tables, one-click follow-ups and numbered sources that open the document at the cited passage.
      <br><br>
      <img src=".github/assets/screenshots/chat.png" alt="Cited chat">
    </td>
    <td width="50%" valign="top">
      <b>Document library</b><br>
      Drop in PDFs, Word, Excel, CSV, Markdown or images and watch each one move through parsing, embedding and summarizing.
      <br><br>
      <img src=".github/assets/screenshots/documents.png" alt="Document library with processing status">
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <a id="deep-research"></a><b>Deep research</b><br>
      Turns one question into a long, cited report from the web, your documents, or both. Download it as Markdown.
      <br><br>
      <img src=".github/assets/screenshots/research.png" alt="Deep research report with sources">
    </td>
    <td width="50%" valign="top">
      <a id="evaluation"></a><b>Evaluation</b><br>
      Upload a golden set, or build one from chat answers you rated down, and track how well search finds the facts (Hit@k, MRR, nDCG) and how good the chat's answers are, question by question.
      <br><br>
      <img src=".github/assets/screenshots/eval.png" alt="Retrieval evaluation metrics">
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <a id="graph"></a><b>Graph</b><br>
      Add resumes, papers or company documents and see the people, companies and topics in them, how they connect across sections, and the sentence each connection was read in. <a href="GRAPH.md">How it works and how to run it</a>.
      <br><br>
      <img src=".github/assets/screenshots/graph.png" alt="Graph sections and what they have in common">
    </td>
    <td width="50%" valign="top">
      <b>Candidate profiles</b><br>
      Each resume of the same person is a version: work and studies with the latest first, projects, skills, and what changed since the last one.
      <br><br>
      <img src=".github/assets/screenshots/graph-profile.png" alt="A candidate's profile with a tab for each resume">
    </td>
  </tr>
</table>

**Also included:** duplicate detection and instant copies across knowledge bases, a summary for every document, per-user upload limits, an optional cross-encoder reranker, and a DocReader load-test tool.

## How it works

```mermaid
flowchart LR
    U[Upload<br/>PDF · Word · Excel · CSV · MD · images] --> P[DocReader<br/>parse + OCR]
    P --> C[Chunk by<br/>headings and tables]
    C --> E[Embed +<br/>summarize]
    E --> Q[(Qdrant<br/>vectors)]
    E --> G[(Postgres<br/>text + keywords)]

    A[Your question] --> PL{Planner}
    PL -->|lookup| S[Hybrid search<br/>vector + keyword + typo]
    PL -->|summarize / compare| SU[Document<br/>summaries]
    PL -->|unclear| CL[Which document?]
    Q --> S
    G --> S
    S --> R[Rank fusion]
    R --> L[LLM answer<br/>with citations]
    SU --> L

    classDef store fill:#0c2f3d,stroke:#06b6d4,color:#e0f2fe
    classDef step fill:#10392d,stroke:#22c55e,color:#ecfdf5
    classDef ask fill:#3b1d5c,stroke:#a855f7,color:#f3e8ff
    class Q,G store
    class U,P,C,E,S,R,SU,CL step
    class A,PL,L ask
```

Documents are processed in the background by a durable queue, so large files survive restarts. [ARCHITECTURE.md](ARCHITECTURE.md) explains every step.

## Quick start

You need Docker. For local development you also need Go 1.26+ and Node.js 20+.

```bash
git clone https://github.com/salmangada/knowledge-base.git
cd knowledge-base
cp .env.example .env     # change JWT_SECRET and the MinIO passwords
make docker-up           # builds and starts everything
```

Open **http://localhost**, create an account, and add a model key under **Settings → Model providers**. Then create a knowledge base, upload a file and start chatting.

<details>
<summary><b>Develop locally (hot reload)</b></summary>

```bash
make setup          # .env, Go modules, frontend packages
make proto-gen      # generate the gRPC code
make dev-infra      # Postgres, Qdrant, Neo4j, MinIO, DocReader in Docker
make run            # backend on http://localhost:8080
make frontend-dev   # frontend on http://localhost:5173
```

The database migrates itself when the backend starts.

</details>

### Run fully local

No API keys, and no data leaves your machine:

```bash
ollama pull nomic-embed-text
ollama pull llama3.2
```

Then set `OLLAMA_ENABLE=true` and `EMBEDDING_PROVIDER=ollama` in `.env`. The embedding size is detected at startup.

## Providers

| | Supported |
|---|---|
| **Chat models** | OpenAI, Anthropic Claude, Google Gemini, DeepSeek, Ollama |
| **Embeddings** | OpenAI, Google Gemini, Ollama, any OpenAI-compatible endpoint |
| **Web search** (deep research) | Tavily, SerpAPI, Brave, SearXNG |

Switching the embedding provider or model means reprocessing your documents, even if the vector size stays the same.

## Tech stack

**Backend:** Go, Gin, PostgreSQL 16 (full-text + `pg_trgm`), Qdrant, MinIO, optional Neo4j<br>
**Parsing:** Python DocReader over gRPC with pymupdf4llm, MarkItDown, RapidOCR and optional MinerU<br>
**Frontend:** Vue 3, TypeScript, Tailwind CSS v4, Pinia

<details>
<summary><b>All make commands</b></summary>

```bash
make docker-up           # start the full stack
make docker-down         # stop it
make dev-infra           # dev infrastructure (rebuilds DocReader)
make dev-infra-down      # stop dev infrastructure
make dev-infra-gpu       # dev infrastructure + MinerU on GPU
make dev-infra-reranker  # add the optional cross-encoder reranker
make graph-rebuild       # fill Neo4j again from Postgres
make run                 # run the Go server
make build               # build the binary
make frontend-dev        # Vite dev server
make frontend-build      # type-check and build the frontend
make check               # everything CI runs
make test                # Go tests
make lint                # golangci-lint
make chat-eval           # score the planner and answers (calls your model)
make eval-gate           # retrieval quality gate, as CI runs it
make eval-baseline       # record new gate scores after an intended change
make loadtest            # load-test DocReader
make proto-gen           # regenerate gRPC code
make setup               # first-time setup
```

</details>

<details>
<summary><b>Troubleshooting</b></summary>

```bash
docker compose logs app          # backend errors
docker compose logs docreader    # parsing problems
docker compose logs qdrant       # vector store problems
curl http://localhost:11434/api/tags   # which Ollama models are installed
```

</details>

## Contributing

Contributions are welcome, from typo fixes to new connectors. Start with a
[`good first issue`](https://github.com/salmangada/knowledge-base/labels/good%20first%20issue)
and read [CONTRIBUTING.md](CONTRIBUTING.md) for setup, checks and pull request steps.

If Knowledge Base is useful to you, **give it a ⭐**. It helps other people find it.

## Acknowledgements

Several design ideas, such as generated questions per chunk, linked chunks and
duplicate detection by content hash, were inspired by
[WeKnora](https://github.com/Tencent/WeKnora) (MIT).

## License

[MIT](LICENSE)
