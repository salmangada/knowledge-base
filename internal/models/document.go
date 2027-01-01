package models

import (
	"database/sql"
	"time"
)

type DocumentStatus string

const (
	DocStatusPending    DocumentStatus = "pending"
	DocStatusProcessing DocumentStatus = "processing"
	DocStatusReady      DocumentStatus = "ready"
	DocStatusFailed     DocumentStatus = "failed"
	// DocStatusAwaitingKey marks a document that is waiting for the owner to add a key.
	DocStatusAwaitingKey DocumentStatus = "awaiting_key"
	// DocStatusPaused: not processed until resumed; error_message gives the reason.
	DocStatusPaused DocumentStatus = "paused"
)

type Document struct {
	ID              string `db:"id" json:"id"`
	KnowledgeBaseID string `db:"knowledge_base_id" json:"knowledge_base_id"`
	UserID          string `db:"user_id" json:"user_id"`
	Title           string `db:"title" json:"title"`
	FileName        string `db:"file_name" json:"file_name"`
	FileType        string `db:"file_type" json:"file_type"`
	FileSize        int64  `db:"file_size" json:"file_size"`
	FilePath        string `db:"file_path" json:"-"`
	// ContentHash is the hex sha256 of the file; "" for documents uploaded
	// before duplicate detection existed.
	ContentHash  string         `db:"content_hash" json:"-"`
	Status       DocumentStatus `db:"status" json:"status"`
	ErrorMessage string         `db:"error_message" json:"error_message,omitempty"`
	ChunkCount   int            `db:"chunk_count" json:"chunk_count"`
	// LLMCalls counts the model calls of the document's latest processing
	// (questions, summary, graph), retries included.
	LLMCalls int `db:"llm_calls" json:"llm_calls"`
	// Summary is written at ingest (migration 000011); "" until then.
	Summary string `db:"summary" json:"summary,omitempty"`
	// IngestTrace is the JSON list of IngestStep, served by the overview.
	IngestTrace []byte `db:"ingest_trace" json:"-"`
	// EmbeddingModel is the "provider/model@dimension" of the document's vectors.
	EmbeddingModel string `db:"embedding_model" json:"-"`
	// CostApproved: the owner resumed it past the cost guard.
	CostApproved bool         `db:"cost_approved" json:"-"`
	CreatedAt    time.Time    `db:"created_at" json:"created_at"`
	UpdatedAt    time.Time    `db:"updated_at" json:"updated_at"`
	DeletedAt    sql.NullTime `db:"deleted_at" json:"-"`

	// Ingest queue state (see migration 000009).
	Stage         IngestStage  `db:"stage" json:"stage"`
	Attempts      int          `db:"attempts" json:"-"`
	NextAttemptAt sql.NullTime `db:"next_attempt_at" json:"-"`
	LockedUntil   sql.NullTime `db:"locked_until" json:"-"`
	LeaseToken    string       `db:"lease_token" json:"-"`
}

// IngestStage is the last pipeline stage a document finished. Processing
// resumes with the stage after it.
type IngestStage string

const (
	StageNone     IngestStage = ""         // nothing done yet: parse (or copy) next
	StageParsed   IngestStage = "parsed"   // chunks stored: generate questions next
	StageEnriched IngestStage = "enriched" // questions stored: embed next
	StageEmbedded IngestStage = "embedded" // vectors stored: summarize (if enabled) or finalize next
	// StageSummarized: the summary stage ran (it may have written no summary,
	// e.g. without a model): finalize next.
	StageSummarized IngestStage = "summarized"
	// Files of a Graph section go from embedded to these instead.
	StageExtracted IngestStage = "extracted" // read by the model: match and save next
	StageConnected IngestStage = "connected" // in the graph: finalize next
)

// DocumentSection is the summary of one section of a document: chunks
// first_chunk..last_chunk (chunk_index values, inclusive).
type DocumentSection struct {
	DocumentID string    `db:"document_id" json:"document_id"`
	Seq        int       `db:"seq" json:"seq"`
	Title      string    `db:"title" json:"title"`
	FirstChunk int       `db:"first_chunk" json:"first_chunk"`
	LastChunk  int       `db:"last_chunk" json:"last_chunk"`
	Summary    string    `db:"summary" json:"summary"`
	CreatedAt  time.Time `db:"created_at" json:"created_at"`
}
