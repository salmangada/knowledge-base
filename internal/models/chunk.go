package models

import "time"

type Chunk struct {
	ID              string `db:"id" json:"id"`
	DocumentID      string `db:"document_id" json:"document_id"`
	KnowledgeBaseID string `db:"knowledge_base_id" json:"knowledge_base_id"`
	Content         string `db:"content" json:"content"`
	ChunkIndex      int    `db:"chunk_index" json:"chunk_index"`
	TokenCount      int    `db:"token_count" json:"token_count"`
	Metadata        string `db:"metadata" json:"metadata"`
	PrevChunkID     string `db:"prev_chunk_id" json:"prev_chunk_id,omitempty"`
	NextChunkID     string `db:"next_chunk_id" json:"next_chunk_id,omitempty"`
	// Embedded is true once the chunk's vector is stored in Qdrant.
	Embedded  bool      `db:"embedded" json:"-"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}
