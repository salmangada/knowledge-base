package models

import (
	"database/sql"
	"time"
)

type Session struct {
	ID              string       `db:"id" json:"id"`
	UserID          string       `db:"user_id" json:"user_id"`
	Title           string       `db:"title" json:"title"`
	KnowledgeBaseID string       `db:"knowledge_base_id" json:"knowledge_base_id,omitempty"`
	CreatedAt       time.Time    `db:"created_at" json:"created_at"`
	UpdatedAt       time.Time    `db:"updated_at" json:"updated_at"`
	DeletedAt       sql.NullTime `db:"deleted_at" json:"-"`
}
