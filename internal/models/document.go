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
	// DocStatusAwaitingKey marks an upload that is waiting for the owner to add an embedding key.
	DocStatusAwaitingKey DocumentStatus = "awaiting_key"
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
	CreatedAt    time.Time      `db:"created_at" json:"created_at"`
	UpdatedAt    time.Time      `db:"updated_at" json:"updated_at"`
	DeletedAt    sql.NullTime   `db:"deleted_at" json:"-"`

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
	StageEmbedded IngestStage = "embedded" // vectors stored: finalize next
)
