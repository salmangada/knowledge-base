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
	ID              string         `db:"id" json:"id"`
	KnowledgeBaseID string         `db:"knowledge_base_id" json:"knowledge_base_id"`
	UserID          string         `db:"user_id" json:"user_id"`
	Title           string         `db:"title" json:"title"`
	FileName        string         `db:"file_name" json:"file_name"`
	FileType        string         `db:"file_type" json:"file_type"`
	FileSize        int64          `db:"file_size" json:"file_size"`
	FilePath        string         `db:"file_path" json:"-"`
	Status          DocumentStatus `db:"status" json:"status"`
	ErrorMessage    string         `db:"error_message" json:"error_message,omitempty"`
	ChunkCount      int            `db:"chunk_count" json:"chunk_count"`
	CreatedAt       time.Time      `db:"created_at" json:"created_at"`
	UpdatedAt       time.Time      `db:"updated_at" json:"updated_at"`
	DeletedAt       sql.NullTime   `db:"deleted_at" json:"-"`
}
