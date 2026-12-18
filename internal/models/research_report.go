package models

import "time"

// ResearchReport is a deep-research run and its result. JSON columns are
// carried as text; nullable outline and completed_at read back as ""/nil.
type ResearchReport struct {
	ID             string     `db:"id" json:"id"`
	UserID         string     `db:"user_id" json:"user_id"`
	Query          string     `db:"query" json:"query"`
	Title          string     `db:"title" json:"title"`
	Preset         string     `db:"preset" json:"preset"`
	SourcesMode    string     `db:"sources_mode" json:"sources_mode"`
	KBIDs          string     `db:"kb_ids" json:"kb_ids"` // JSON text
	SearchProvider string     `db:"search_provider" json:"search_provider"`
	LLMProvider    string     `db:"llm_provider" json:"llm_provider"`
	LLMModel       string     `db:"llm_model" json:"llm_model"`
	Status         string     `db:"status" json:"status"`
	Outline        string     `db:"outline" json:"outline,omitempty"`
	ReportMD       string     `db:"report_md" json:"report_md,omitempty"`
	Sources        string     `db:"sources" json:"sources"`
	Stats          string     `db:"stats" json:"stats"`
	Error          string     `db:"error" json:"error,omitempty"`
	CreatedAt      time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at" json:"updated_at"`
	CompletedAt    *time.Time `db:"completed_at" json:"completed_at,omitempty"`
}

// ResearchEvent is one progress event of a run, ordered by Seq.
type ResearchEvent struct {
	ReportID  string    `db:"report_id" json:"report_id"`
	Seq       int       `db:"seq" json:"seq"`
	Type      string    `db:"type" json:"type"`
	Data      string    `db:"data" json:"data"` // JSON text
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}
