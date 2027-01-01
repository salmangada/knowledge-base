package models

import (
	"database/sql"
	"time"
)

// Types of a knowledge base. A Graph section is stored as one too, so that
// upload, the queue and limits are shared, but it is never listed with them.
const (
	KBTypeGeneral = "general"
	KBTypeGraph   = "graph"
)

type KnowledgeBase struct {
	ID          string       `db:"id" json:"id"`
	UserID      string       `db:"user_id" json:"user_id"`
	Name        string       `db:"name" json:"name"`
	Description string       `db:"description" json:"description"`
	Type        string       `db:"type" json:"type"` // KBTypeGeneral or KBTypeGraph
	DocCount    int          `db:"doc_count" json:"doc_count"`
	CreatedAt   time.Time    `db:"created_at" json:"created_at"`
	UpdatedAt   time.Time    `db:"updated_at" json:"updated_at"`
	DeletedAt   sql.NullTime `db:"deleted_at" json:"-"`
}
