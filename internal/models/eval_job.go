package models

import "time"

type EvalJob struct {
	ID        string    `db:"id" json:"id"`
	UserID    string    `db:"user_id" json:"user_id"`
	KBIDs     string    `db:"kb_ids" json:"kb_ids"`
	Dataset   string    `db:"dataset" json:"-"`
	Status    string    `db:"status" json:"status"`
	Report    string    `db:"report" json:"report,omitempty"`
	Error     string    `db:"error" json:"error,omitempty"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}
