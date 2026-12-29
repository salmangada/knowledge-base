package models

import "time"

type EvalJob struct {
	ID      string `db:"id" json:"id"`
	UserID  string `db:"user_id" json:"user_id"`
	KBIDs   string `db:"kb_ids" json:"kb_ids"`
	Dataset string `db:"dataset" json:"-"`
	// DatasetName is the golden file's name ("" for the built-in set).
	DatasetName string `db:"dataset_name" json:"dataset_name"`
	QueryCount  int    `db:"query_count" json:"query_count"`
	// KBNames is a JSON array of {id, name}: the knowledge bases searched,
	// as named when the run was created.
	KBNames   string    `db:"kb_names" json:"-"`
	Status    string    `db:"status" json:"status"`
	Report    string    `db:"report" json:"report,omitempty"`
	Error     string    `db:"error" json:"error,omitempty"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}
