package models

import "time"

type Chunk struct {
	ID              string    `db:"id" json:"id"`
	DocumentID      string    `db:"document_id" json:"document_id"`
	KnowledgeBaseID string    `db:"knowledge_base_id" json:"knowledge_base_id"`
	Content         string    `db:"content" json:"content"`
	ChunkIndex      int       `db:"chunk_index" json:"chunk_index"`
	TokenCount      int       `db:"token_count" json:"token_count"`
	Metadata        string    `db:"metadata" json:"metadata"`
	CreatedAt       time.Time `db:"created_at" json:"created_at"`
}
