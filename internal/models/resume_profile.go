package models

import "time"

type ResumeProfile struct {
	ID              string    `db:"id" json:"id"`
	DocumentID      string    `db:"document_id" json:"document_id"`
	KnowledgeBaseID string    `db:"knowledge_base_id" json:"knowledge_base_id"`
	CandidateName   string    `db:"candidate_name" json:"candidate_name"`
	Email           string    `db:"email" json:"email"`
	Phone           string    `db:"phone" json:"phone"`
	Summary         string    `db:"summary" json:"summary"`
	Skills          string    `db:"skills" json:"skills"`                   // JSONB stored as string
	Experience      string    `db:"experience" json:"experience"`           // JSONB stored as string
	Education       string    `db:"education" json:"education"`             // JSONB stored as string
	Certifications  string    `db:"certifications" json:"certifications"`   // JSONB stored as string
	RawExtracted    string    `db:"raw_extracted" json:"raw_extracted"`     // JSONB stored as string
	CreatedAt       time.Time `db:"created_at" json:"created_at"`
	UpdatedAt       time.Time `db:"updated_at" json:"updated_at"`
}
