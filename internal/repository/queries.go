package repository

// User queries
const (
	UserInsert = `
		INSERT INTO users (id, email, password, name, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`

	UserSelectByID = `
		SELECT * FROM users WHERE id = $1 AND deleted_at IS NULL`

	UserSelectByEmail = `
		SELECT * FROM users WHERE email = $1 AND deleted_at IS NULL`
)

// KnowledgeBase queries
const (
	KBInsert = `
		INSERT INTO knowledge_bases (id, user_id, name, description, doc_count, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`

	KBSelectByID = `
		SELECT * FROM knowledge_bases WHERE id = $1 AND deleted_at IS NULL`

	KBSelectByUserID = `
		SELECT * FROM knowledge_bases WHERE user_id = $1 AND deleted_at IS NULL ORDER BY created_at DESC`

	KBUpdate = `
		UPDATE knowledge_bases
		SET name = $1, description = $2, doc_count = $3, updated_at = $4
		WHERE id = $5 AND deleted_at IS NULL`

	KBSoftDelete = `
		UPDATE knowledge_bases SET deleted_at = $1 WHERE id = $2`

	KBIncrementDocCount = `
		UPDATE knowledge_bases SET doc_count = doc_count + $1, updated_at = $2 WHERE id = $3 AND deleted_at IS NULL`
)

// Document queries
const (
	DocInsert = `
		INSERT INTO documents (id, knowledge_base_id, user_id, title, file_name, file_type, file_size, file_path, status, error_message, chunk_count, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`

	DocSelectByID = `
		SELECT * FROM documents WHERE id = $1 AND deleted_at IS NULL`

	DocCountByKB = `
		SELECT COUNT(*) FROM documents WHERE knowledge_base_id = $1 AND deleted_at IS NULL`

	DocSelectByKB = `
		SELECT * FROM documents WHERE knowledge_base_id = $1 AND deleted_at IS NULL ORDER BY created_at DESC LIMIT $2 OFFSET $3`

	DocUpdateStatus = `
		UPDATE documents SET status = $1, error_message = $2, updated_at = $3 WHERE id = $4 AND deleted_at IS NULL`

	DocUpdateChunkCount = `
		UPDATE documents SET chunk_count = $1, updated_at = $2 WHERE id = $3 AND deleted_at IS NULL`

	DocSoftDelete = `
		UPDATE documents SET deleted_at = $1 WHERE id = $2`
)

// Chunk queries
const (
	ChunkInsert = `
		INSERT INTO chunks (id, document_id, knowledge_base_id, content, chunk_index, token_count, metadata, created_at)
		VALUES (:id, :document_id, :knowledge_base_id, :content, :chunk_index, :token_count, :metadata, :created_at)`

	ChunkSelectByID = `
		SELECT * FROM chunks WHERE id = $1`

	ChunkSelectByDocID = `
		SELECT * FROM chunks WHERE document_id = $1 ORDER BY chunk_index ASC`

	ChunkSelectByIDs = `
		SELECT * FROM chunks WHERE id IN (?)`

	ChunkDeleteByDocID = `
		DELETE FROM chunks WHERE document_id = $1`
)

// Session queries
const (
	SessionInsert = `
		INSERT INTO sessions (id, user_id, title, knowledge_base_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`

	SessionSelectByID = `
		SELECT * FROM sessions WHERE id = $1 AND deleted_at IS NULL`

	SessionSelectByUserID = `
		SELECT * FROM sessions WHERE user_id = $1 AND deleted_at IS NULL ORDER BY updated_at DESC`

	SessionUpdate = `
		UPDATE sessions
		SET title = $1, knowledge_base_id = $2, updated_at = $3
		WHERE id = $4 AND deleted_at IS NULL`

	SessionSoftDelete = `
		UPDATE sessions SET deleted_at = $1 WHERE id = $2`
)

// Message queries
const (
	MessageInsert = `
		INSERT INTO messages (id, session_id, role, content, "references", created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`

	MessageSelectBySession = `
		SELECT * FROM messages WHERE session_id = $1 ORDER BY created_at DESC LIMIT $2`

	MessageDeleteBySessionID = `
		DELETE FROM messages WHERE session_id = $1`
)
