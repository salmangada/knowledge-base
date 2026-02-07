# AI Knowledge Base - Architecture Deep Dive

This document explains the complete data flow, storage mechanisms, and AI pipeline of the Knowledge Base system.

## Table of Contents

1. [System Overview](#system-overview)
2. [Document Ingestion Pipeline](#document-ingestion-pipeline)
3. [Vector Storage (Qdrant)](#vector-storage-qdrant)
4. [Knowledge Graph (Neo4j)](#knowledge-graph-neo4j)
5. [Embedding Process](#embedding-process)
6. [RAG Chat Pipeline](#rag-chat-pipeline)
7. [Hybrid Search](#hybrid-search)
8. [Re-ranking](#re-ranking)
9. [Response Generation](#response-generation)

---

## System Overview

```
┌─────────────────────────────────────────────────────────────────────────────────┐
│                              USER INTERACTION                                    │
│                    (Upload Documents / Ask Questions)                           │
└─────────────────────────────────────────────────────────────────────────────────┘
                                      │
                                      ▼
┌─────────────────────────────────────────────────────────────────────────────────┐
│                              GO API SERVER                                       │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────┐  ┌─────────────┐            │
│  │  Document   │  │    Chat     │  │   Search    │  │   Rerank    │            │
│  │  Service    │  │   Service   │  │   Service   │  │   Service   │            │
│  └─────────────┘  └─────────────┘  └─────────────┘  └─────────────┘            │
│         │                │                │                │                    │
│         ▼                ▼                ▼                ▼                    │
│  ┌─────────────────────────────────────────────────────────────────┐           │
│  │                     EMBEDDING SERVICE                            │           │
│  │              (OpenAI / Ollama text-to-vector)                   │           │
│  └─────────────────────────────────────────────────────────────────┘           │
└─────────────────────────────────────────────────────────────────────────────────┘
         │                │                │                │
         ▼                ▼                ▼                ▼
┌──────────────┐  ┌──────────────┐  ┌──────────────┐  ┌──────────────┐
│  PostgreSQL  │  │    Qdrant    │  │    Neo4j     │  │  LLM APIs    │
│  (Metadata)  │  │  (Vectors)   │  │   (Graph)    │  │ (Generation) │
└──────────────┘  └──────────────┘  └──────────────┘  └──────────────┘
```

---

## Document Ingestion Pipeline

When a user uploads a document, it goes through a multi-stage processing pipeline:

```
┌─────────────┐     ┌─────────────┐     ┌─────────────┐     ┌─────────────┐
│   Upload    │────▶│    Parse    │────▶│    Chunk    │────▶│    Embed    │
│   (File)    │     │  (Extract)  │     │   (Split)   │     │  (Vectors)  │
└─────────────┘     └─────────────┘     └─────────────┘     └─────────────┘
                                                                   │
                    ┌──────────────────────────────────────────────┤
                    │                                              │
                    ▼                                              ▼
             ┌─────────────┐                               ┌─────────────┐
             │   Qdrant    │                               │    Neo4j    │
             │   (Store    │                               │   (Entity   │
             │   Vectors)  │                               │   Extract)  │
             └─────────────┘                               └─────────────┘
```

### Stage 1: Upload & Save
```go
// File saved to disk, metadata to PostgreSQL
Document {
    ID:              "uuid",
    KnowledgeBaseID: "kb-uuid",
    Title:           "resume.pdf",
    FileName:        "resume.pdf",
    FileType:        "application/pdf",
    FileSize:        102400,
    FilePath:        "./uploads/uuid/resume.pdf",
    Status:          "pending"  // pending → processing → ready/failed
}
```

### Stage 2: Parse (DocReader Service)
The Python DocReader service extracts text via gRPC:

```
┌─────────────────────────────────────────────────────────┐
│                    DocReader Service                     │
├─────────────────────────────────────────────────────────┤
│  PDF Parser     │ pdfplumber + PaddleOCR fallback      │
│  DOCX Parser    │ python-docx                           │
│  Excel Parser   │ openpyxl (sheets → markdown tables)  │
│  Image Parser   │ PaddleOCR                             │
│  Text Parser    │ chardet encoding detection            │
└─────────────────────────────────────────────────────────┘
```

For scanned PDFs or images, PaddleOCR extracts text from visual content.

### Stage 3: Chunk (Text Splitting)
Large documents are split into overlapping chunks for better retrieval:

```
Original Document (5000 tokens)
         │
         ▼
┌─────────────────────────────────────────────────────────┐
│              Recursive Text Splitter                     │
│  - chunk_size: 512 tokens                               │
│  - chunk_overlap: 50 tokens                             │
│  - Splits on: paragraphs → sentences → words            │
└─────────────────────────────────────────────────────────┘
         │
         ▼
┌────────┐ ┌────────┐ ┌────────┐ ┌────────┐ ┌────────┐
│Chunk 0 │ │Chunk 1 │ │Chunk 2 │ │Chunk 3 │ │Chunk 4 │
│512 tok │ │512 tok │ │512 tok │ │512 tok │ │412 tok │
└────────┘ └────────┘ └────────┘ └────────┘ └────────┘
     │          │          │          │          │
     └──────────┴──────────┴──────────┴──────────┘
                    50 token overlap
```

**Why overlap?** Ensures context isn't lost at chunk boundaries. A sentence split across chunks remains searchable.

### Stage 4: Embed & Store
Each chunk is converted to a vector and stored in Qdrant (and optionally Neo4j).

---

## Vector Storage (Qdrant)

Qdrant stores document chunks as high-dimensional vectors for semantic similarity search.

### Data Structure

```
┌─────────────────────────────────────────────────────────────────────┐
│                         QDRANT COLLECTION                            │
│                        "kb_embeddings"                               │
├─────────────────────────────────────────────────────────────────────┤
│  Point {                                                             │
│    id: "chunk-uuid",                                                │
│    vector: [0.023, -0.156, 0.892, ...],  // 1536 or 768 dimensions │
│    payload: {                                                        │
│      document_id: "doc-uuid",                                       │
│      knowledge_base_id: "kb-uuid",                                  │
│      chunk_index: 0,                                                │
│      content: "Salman Singh is a software engineer..."             │
│    }                                                                 │
│  }                                                                   │
└─────────────────────────────────────────────────────────────────────┘
```

### Vector Dimensions
| Provider | Model | Dimensions |
|----------|-------|------------|
| OpenAI | text-embedding-3-small | 1536 |
| OpenAI | text-embedding-3-large | 3072 |
| Ollama | nomic-embed-text | 768 |
| Ollama | mxbai-embed-large | 1024 |

### How Qdrant Search Works

```
User Query: "What is Salman's experience?"
         │
         ▼
┌─────────────────────────────────────────┐
│         EMBEDDING SERVICE               │
│  "What is Salman's experience?"         │
│           ↓                             │
│  [0.045, -0.123, 0.789, ...]           │
│       (query vector)                    │
└─────────────────────────────────────────┘
         │
         ▼
┌─────────────────────────────────────────┐
│         QDRANT SIMILARITY SEARCH        │
│                                         │
│  Algorithm: HNSW (Hierarchical          │
│             Navigable Small World)      │
│                                         │
│  Metric: Cosine Similarity              │
│                                         │
│  cos(query, chunk) = (q · c) / (|q||c|) │
│                                         │
│  Returns: Top-K most similar chunks     │
└─────────────────────────────────────────┘
         │
         ▼
┌─────────────────────────────────────────┐
│  Results (sorted by similarity score)   │
│  ┌────────────────────────────────────┐ │
│  │ Chunk 47: score=0.89               │ │
│  │ "Salman has 5 years experience..." │ │
│  ├────────────────────────────────────┤ │
│  │ Chunk 12: score=0.82               │ │
│  │ "Experience includes Python..."    │ │
│  ├────────────────────────────────────┤ │
│  │ Chunk 93: score=0.78               │ │
│  │ "Professional background..."       │ │
│  └────────────────────────────────────┘ │
└─────────────────────────────────────────┘
```

### Qdrant Operations

```go
// Upsert (insert/update vectors)
qdrantStore.Upsert(ctx, points)

// Search
qdrantStore.Search(ctx, queryVector, knowledgeBaseIDs, topK)

// Delete (when document is removed)
qdrantStore.DeleteByDocumentID(ctx, documentID)
```

---

## Knowledge Graph (Neo4j)

Neo4j stores entities and relationships extracted from documents, enabling graph-based retrieval.

### Graph Structure

```
┌─────────────────────────────────────────────────────────────────────┐
│                         NEO4J GRAPH                                  │
├─────────────────────────────────────────────────────────────────────┤
│                                                                      │
│    ┌─────────┐         WORKS_AT         ┌─────────────┐            │
│    │ Person  │ ──────────────────────▶  │Organization │            │
│    │ Salman  │                          │  Acme Corp  │            │
│    └─────────┘                          └─────────────┘            │
│         │                                      │                    │
│         │ HAS_SKILL                           │ LOCATED_IN         │
│         ▼                                      ▼                    │
│    ┌─────────┐                          ┌─────────────┐            │
│    │ Skill   │                          │  Location   │            │
│    │ Python  │                          │  New York   │            │
│    └─────────┘                          └─────────────┘            │
│                                                                      │
└─────────────────────────────────────────────────────────────────────┘
```

### Entity Types
- **Person**: People mentioned in documents
- **Organization**: Companies, institutions
- **Concept**: Technical concepts, methodologies
- **Product**: Software, tools, products
- **Location**: Places, cities, countries
- **Event**: Conferences, milestones

### Entity Extraction Process

```
Document Chunk
     │
     ▼
┌─────────────────────────────────────────┐
│         LLM ENTITY EXTRACTION           │
│                                         │
│  Prompt: "Extract entities from:        │
│   'Salman worked at Google on the       │
│    TensorFlow team in Mountain View'"   │
│                                         │
│  Response: [                            │
│    {name: "Salman", type: "person"},    │
│    {name: "Google", type: "org"},       │
│    {name: "TensorFlow", type: "product"},│
│    {name: "Mountain View", type: "loc"} │
│  ]                                      │
└─────────────────────────────────────────┘
     │
     ▼
┌─────────────────────────────────────────┐
│         NEO4J STORAGE                   │
│                                         │
│  CREATE (g:Person {name: "Salman"})     │
│  CREATE (c:Organization {name:"Google"})│
│  CREATE (g)-[:WORKS_AT]->(c)            │
│  CREATE (g)-[:MENTIONED_IN]->(chunk)    │
└─────────────────────────────────────────┘
```

### Neo4j Search (Graph Traversal)

```cypher
// Find all entities related to query terms
MATCH (e:Entity)-[:MENTIONED_IN]->(c:Chunk)
WHERE e.name CONTAINS "Salman"
  AND c.knowledge_base_id IN $kbIds
RETURN c.content, c.chunk_id
ORDER BY c.relevance DESC
LIMIT 10
```

---

## Embedding Process

Embeddings convert text into numerical vectors that capture semantic meaning.

### How Embeddings Work

```
┌─────────────────────────────────────────────────────────────────────┐
│                      EMBEDDING PROCESS                               │
├─────────────────────────────────────────────────────────────────────┤
│                                                                      │
│  Input Text: "Machine learning is a subset of artificial            │
│               intelligence that enables systems to learn"           │
│                                                                      │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │                    TRANSFORMER MODEL                         │   │
│  │  (text-embedding-3-small / nomic-embed-text)                │   │
│  │                                                              │   │
│  │  1. Tokenization: ["Machine", "learning", "is", ...]        │   │
│  │  2. Token Embeddings: Each token → vector                    │   │
│  │  3. Attention Layers: Contextualize tokens                   │   │
│  │  4. Pooling: Combine into single vector                      │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  Output Vector: [0.023, -0.156, 0.892, 0.445, -0.234, ...]         │
│                  (1536 dimensions for OpenAI)                       │
│                                                                      │
└─────────────────────────────────────────────────────────────────────┘
```

### Semantic Similarity

Embeddings place semantically similar text close together in vector space:

```
Vector Space (simplified to 2D)

        ▲
        │
        │    • "AI and machine learning"
        │         • "Deep learning models"
        │              • "Neural networks"
        │
        │
        │                               • "Cooking recipes"
        │                                    • "Italian cuisine"
        │
        └──────────────────────────────────────────────▶

Similar concepts cluster together, enabling semantic search
(not just keyword matching)
```

### Batch Embedding with Goroutine Pool

```go
// Concurrent embedding for large documents
┌─────────────────────────────────────────────────────────────────────┐
│                    BATCH EMBEDDING PROCESS                          │
├─────────────────────────────────────────────────────────────────────┤
│                                                                      │
│  Document with 100 chunks                                           │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────┐                       │
│  │         Goroutine Pool (ants)           │                       │
│  │         Pool Size: 5 workers            │                       │
│  │         Batch Size: 5 chunks            │                       │
│  └─────────────────────────────────────────┘                       │
│         │                                                            │
│         ├──▶ Worker 1: Embed chunks [0-4]                          │
│         ├──▶ Worker 2: Embed chunks [5-9]                          │
│         ├──▶ Worker 3: Embed chunks [10-14]                        │
│         ├──▶ Worker 4: Embed chunks [15-19]                        │
│         └──▶ Worker 5: Embed chunks [20-24]                        │
│                        ...                                          │
│         │                                                            │
│         ▼                                                            │
│  All 100 chunks embedded in parallel                                │
│                                                                      │
└─────────────────────────────────────────────────────────────────────┘
```

---

## RAG Chat Pipeline

RAG (Retrieval-Augmented Generation) combines search with LLM generation.

### Complete Pipeline Flow

```
┌─────────────────────────────────────────────────────────────────────┐
│                       RAG CHAT PIPELINE                              │
│                     (8 Sequential Stages)                           │
├─────────────────────────────────────────────────────────────────────┤
│                                                                      │
│  User: "What programming languages does Salman know?"               │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │ STAGE 1: Load History                                        │   │
│  │ Fetch last N messages from session for context               │   │
│  │ History: [{user: "Tell me about Salman"},                    │   │
│  │          {assistant: "Salman is a software engineer..."}]    │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │ STAGE 2: Query Rewrite                                       │   │
│  │ LLM resolves pronouns/references using history               │   │
│  │ Original: "What languages does he know?"                     │   │
│  │ Rewritten: "What programming languages does Salman know?"    │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │ STAGE 3: Hybrid Search                                       │   │
│  │ Parallel search across Qdrant (vectors) + Neo4j (graph)     │   │
│  │ Returns: 10 candidate chunks                                 │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │ STAGE 4: Re-rank                                             │   │
│  │ LLM scores each chunk's relevance to query                   │   │
│  │ Input: 10 chunks → Output: Scored & sorted chunks            │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │ STAGE 5: Filter Top-K                                        │   │
│  │ Select top 5 most relevant chunks                            │   │
│  │ Apply score threshold (e.g., > 0.5)                          │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │ STAGE 6: Format Context                                      │   │
│  │ Build prompt with retrieved chunks                           │   │
│  │ "Based on the following context: [chunks]                    │   │
│  │  Answer the question: [query]"                               │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │ STAGE 7: Stream Generate                                     │   │
│  │ LLM generates response with SSE streaming                    │   │
│  │ Tokens streamed to client in real-time                       │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │ STAGE 8: Save Messages                                       │   │
│  │ Persist user query + assistant response to database          │   │
│  └─────────────────────────────────────────────────────────────┘   │
│                                                                      │
└─────────────────────────────────────────────────────────────────────┘
```

---

## Hybrid Search

Combines vector similarity (Qdrant) with graph traversal (Neo4j) for better retrieval.

### Search Flow

```
┌─────────────────────────────────────────────────────────────────────┐
│                        HYBRID SEARCH                                 │
├─────────────────────────────────────────────────────────────────────┤
│                                                                      │
│  Query: "What programming languages does Salman know?"              │
│         │                                                            │
│         ├────────────────────┬───────────────────────┐              │
│         │                    │                       │              │
│         ▼                    ▼                       ▼              │
│  ┌─────────────┐    ┌─────────────────┐    ┌───────────────┐       │
│  │   Embed     │    │  QDRANT SEARCH  │    │ NEO4J SEARCH  │       │
│  │   Query     │───▶│  (Vector)       │    │ (Graph)       │       │
│  └─────────────┘    │                 │    │               │       │
│                     │ Cosine sim on   │    │ Match entity  │       │
│                     │ query vector    │    │ "Salman" and  │       │
│                     │                 │    │ traverse to   │       │
│                     │ Returns chunks  │    │ related chunks│       │
│                     │ by semantic     │    │               │       │
│                     │ similarity      │    │ Returns chunks│       │
│                     │                 │    │ by graph      │       │
│                     │                 │    │ relationships │       │
│                     └────────┬────────┘    └───────┬───────┘       │
│                              │                     │                │
│                              ▼                     ▼                │
│                     ┌─────────────────────────────────────┐        │
│                     │         MERGE & DEDUPLICATE         │        │
│                     │                                     │        │
│                     │  • Combine results from both        │        │
│                     │  • Remove duplicate chunks          │        │
│                     │  • Score fusion (RRF or weighted)   │        │
│                     └─────────────────────────────────────┘        │
│                              │                                      │
│                              ▼                                      │
│                     ┌─────────────────────────────────────┐        │
│                     │     10 Candidate Chunks              │        │
│                     │     (ready for re-ranking)          │        │
│                     └─────────────────────────────────────┘        │
│                                                                      │
└─────────────────────────────────────────────────────────────────────┘
```

### Why Hybrid Search?

| Approach | Strengths | Weaknesses |
|----------|-----------|------------|
| **Vector Only** | Semantic understanding, handles synonyms | May miss exact matches, entity relationships |
| **Graph Only** | Precise entity matching, relationships | No semantic similarity, requires entity extraction |
| **Hybrid** | Best of both worlds | More complex, slightly slower |

---

## Re-ranking

LLM-based re-ranking improves retrieval quality by scoring passage relevance.

### Re-ranking Process

```
┌─────────────────────────────────────────────────────────────────────┐
│                         RE-RANKING                                   │
├─────────────────────────────────────────────────────────────────────┤
│                                                                      │
│  Query: "What programming languages does Salman know?"              │
│                                                                      │
│  Candidate Chunks (from hybrid search):                             │
│  ┌────────────────────────────────────────────────────────────────┐│
│  │ [0] "Salman has 5 years of experience..."       (score: 0.82) ││
│  │ [1] "Skills include Python, Go, JavaScript..." (score: 0.79) ││
│  │ [2] "The company was founded in 2010..."        (score: 0.75) ││
│  │ [3] "Salman graduated from Stanford..."         (score: 0.73) ││
│  │ [4] "Programming languages used: Python..."     (score: 0.71) ││
│  └────────────────────────────────────────────────────────────────┘│
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │                    LLM RE-RANKER                             │   │
│  │                                                              │   │
│  │  Prompt: "Score each passage's relevance to the query       │   │
│  │          on a scale of 0.0 to 1.0"                          │   │
│  │                                                              │   │
│  │  Query: "What programming languages does Salman know?"      │   │
│  │                                                              │   │
│  │  [0] "Salman has 5 years of experience..."                  │   │
│  │  [1] "Skills include Python, Go, JavaScript..."             │   │
│  │  [2] "The company was founded in 2010..."                   │   │
│  │  ...                                                         │   │
│  │                                                              │   │
│  │  Response: [                                                 │   │
│  │    {"index": 1, "score": 0.95},  // Most relevant!          │   │
│  │    {"index": 4, "score": 0.90},                             │   │
│  │    {"index": 0, "score": 0.60},                             │   │
│  │    {"index": 3, "score": 0.30},                             │   │
│  │    {"index": 2, "score": 0.10}   // Not relevant            │   │
│  │  ]                                                           │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  Re-ranked Chunks (sorted by LLM score):                            │
│  ┌────────────────────────────────────────────────────────────────┐│
│  │ [1] "Skills include Python, Go, JavaScript..." (score: 0.95) ││
│  │ [4] "Programming languages used: Python..."    (score: 0.90) ││
│  │ [0] "Salman has 5 years of experience..."      (score: 0.60) ││
│  └────────────────────────────────────────────────────────────────┘│
│                                                                      │
│  Chunks [2] and [3] filtered out (score < threshold 0.5)           │
│                                                                      │
└─────────────────────────────────────────────────────────────────────┘
```

### Why Re-rank?

1. **Semantic Precision**: Vector search finds "similar" text, but LLM understands if it actually answers the question
2. **Cross-Encoder Power**: LLM sees query AND passage together, enabling deeper relevance assessment
3. **Filtering Noise**: Removes tangentially related but unhelpful chunks

### Score Fusion

Final chunk score combines original vector score with rerank score:

```
final_score = (vector_score + rerank_score) / 2
```

---

## Response Generation

The final stage streams the LLM response to the user.

### Generation Process

```
┌─────────────────────────────────────────────────────────────────────┐
│                     RESPONSE GENERATION                              │
├─────────────────────────────────────────────────────────────────────┤
│                                                                      │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │                    PROMPT CONSTRUCTION                       │   │
│  │                                                              │   │
│  │  System: "You are a professional AI knowledge assistant.    │   │
│  │          Answer questions based on the provided context."   │   │
│  │                                                              │   │
│  │  History: [previous messages in conversation]               │   │
│  │                                                              │   │
│  │  Context: "## Retrieved Knowledge                           │   │
│  │           --- Source 1 (score: 0.95) ---                    │   │
│  │           Skills include Python, Go, JavaScript...          │   │
│  │                                                              │   │
│  │           --- Source 2 (score: 0.90) ---                    │   │
│  │           Programming languages used: Python, TypeScript... │   │
│  │                                                              │   │
│  │           ## User Question                                   │   │
│  │           What programming languages does Salman know?"     │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │                    LLM STREAMING                             │   │
│  │                                                              │   │
│  │  Provider: OpenAI / Claude / Ollama                         │   │
│  │  Model: gpt-4o-mini / claude-sonnet-4 / llama3.2             │   │
│  │                                                              │   │
│  │  Streaming tokens via SSE:                                   │   │
│  │  "Based" → "on" → "the" → "knowledge" → "base," → ...       │   │
│  └─────────────────────────────────────────────────────────────┘   │
│         │                                                            │
│         ▼                                                            │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │                    SSE STREAM TO CLIENT                      │   │
│  │                                                              │   │
│  │  event: references                                           │   │
│  │  data: {"references": [{"content": "...", "score": 0.95}]}  │   │
│  │                                                              │   │
│  │  event: stream                                               │   │
│  │  data: {"content": "Based", "done": false}                  │   │
│  │                                                              │   │
│  │  event: stream                                               │   │
│  │  data: {"content": " on the knowledge base,", "done": false}│   │
│  │                                                              │   │
│  │  event: stream                                               │   │
│  │  data: {"content": " Salman knows:", "done": false}         │   │
│  │                                                              │   │
│  │  ...                                                         │   │
│  │                                                              │   │
│  │  event: complete                                             │   │
│  │  data: {"done": true}                                       │   │
│  └─────────────────────────────────────────────────────────────┘   │
│                                                                      │
└─────────────────────────────────────────────────────────────────────┘
```

### Final Response Example

```
Based on the knowledge base, Salman knows the following programming languages:

**Primary Languages:**
- Python
- Go
- JavaScript/TypeScript

**Additional Skills:**
- SQL
- Shell scripting

*Sources: Resume document, Skills section*
```

---

## Data Flow Summary

```
┌─────────────────────────────────────────────────────────────────────┐
│                    COMPLETE DATA FLOW                                │
├─────────────────────────────────────────────────────────────────────┤
│                                                                      │
│  INGESTION:                                                         │
│  Document → Parse → Chunk → Embed → Store (Qdrant + Neo4j)         │
│                                                                      │
│  RETRIEVAL:                                                         │
│  Query → Embed → Hybrid Search → Re-rank → Top-K Selection         │
│                                                                      │
│  GENERATION:                                                        │
│  Context + Query → LLM → Streaming Response                         │
│                                                                      │
└─────────────────────────────────────────────────────────────────────┘
```

---

## Configuration Reference

| Parameter | Description | Default |
|-----------|-------------|---------|
| `embedding_top_k` | Chunks retrieved from vector search | 10 |
| `rerank_top_k` | Chunks kept after re-ranking | 5 |
| `vector_threshold` | Minimum vector similarity score | 0.5 |
| `rerank_threshold` | Minimum re-rank score | 0.5 |
| `chunk_size` | Tokens per chunk | 512 |
| `chunk_overlap` | Overlapping tokens | 50 |
| `max_rounds` | Conversation history length | 5 |
| `enable_rewrite` | Query rewriting with history | true |
| `enable_rerank` | LLM-based re-ranking | true |
