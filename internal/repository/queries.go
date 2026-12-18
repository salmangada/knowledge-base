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
		INSERT INTO knowledge_bases (id, user_id, name, description, type, doc_count, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`

	KBSelectByID = `
		SELECT * FROM knowledge_bases WHERE id = $1 AND deleted_at IS NULL`

	KBSelectByUserID = `
		SELECT * FROM knowledge_bases WHERE user_id = $1 AND deleted_at IS NULL ORDER BY created_at DESC`

	KBUpdate = `
		UPDATE knowledge_bases
		SET name = $1, description = $2, type = $3, doc_count = $4, updated_at = $5
		WHERE id = $6 AND deleted_at IS NULL`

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

	DocSelectByUserAndStatus = `
		SELECT * FROM documents WHERE user_id = $1 AND status = $2 AND ($3::text = '' OR knowledge_base_id = $3) AND deleted_at IS NULL ORDER BY created_at ASC`

	// DocSetStatusIf is a single atomic compare-and-set on the status.
	DocSetStatusIf = `
		UPDATE documents SET status = $1, error_message = '', updated_at = $2 WHERE id = $3 AND status = ANY($4) AND deleted_at IS NULL`

	DocMarkInterrupted = `
		UPDATE documents SET status = 'failed', error_message = $1, updated_at = $2 WHERE status IN ('pending', 'processing') AND deleted_at IS NULL`

	DocSoftDelete = `
		UPDATE documents SET deleted_at = $1 WHERE id = $2`
)

// Chunk queries
const chunkSelectColumns = "id, document_id, knowledge_base_id, content, chunk_index, token_count, metadata, prev_chunk_id, next_chunk_id, created_at"

const (
	ChunkInsert = `
		INSERT INTO chunks (id, document_id, knowledge_base_id, content, chunk_index, token_count, metadata, prev_chunk_id, next_chunk_id, created_at)
		VALUES (:id, :document_id, :knowledge_base_id, :content, :chunk_index, :token_count, :metadata, :prev_chunk_id, :next_chunk_id, :created_at)`

	ChunkSelectByID = `
		SELECT ` + chunkSelectColumns + ` FROM chunks WHERE id = $1`

	ChunkSelectByDocID = `
		SELECT ` + chunkSelectColumns + ` FROM chunks WHERE document_id = $1 ORDER BY chunk_index ASC`

	ChunkSelectByIDs = `
		SELECT ` + chunkSelectColumns + ` FROM chunks WHERE id IN (?)`

	ChunkDeleteByDocID = `
		DELETE FROM chunks WHERE document_id = $1`

	ChunkSelectNeighbors = `
		SELECT ` + chunkSelectColumns + ` FROM chunks WHERE document_id = $1
		AND chunk_index BETWEEN $2 AND $3
		ORDER BY chunk_index ASC`

	ChunkFullTextSearch = `
		SELECT id, document_id, knowledge_base_id, content, chunk_index, token_count, metadata, created_at,
			ts_rank(search_vector, websearch_to_tsquery('english', $1)) AS rank
		FROM chunks
		WHERE search_vector @@ websearch_to_tsquery('english', $1)
			AND knowledge_base_id = ANY($2)
		ORDER BY rank DESC
		LIMIT $3`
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

// ResumeProfile queries
const (
	ResumeProfileInsert = `
		INSERT INTO resume_profiles (id, document_id, knowledge_base_id, candidate_name, email, phone, summary, skills, experience, education, certifications, raw_extracted, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`

	ResumeProfileSelectByDocID = `
		SELECT * FROM resume_profiles WHERE document_id = $1`

	ResumeProfileSelectByKBID = `
		SELECT * FROM resume_profiles WHERE knowledge_base_id = $1 ORDER BY candidate_name ASC`

	ResumeProfileSearchByName = `
		SELECT * FROM resume_profiles
		WHERE knowledge_base_id = ANY($1)
		AND candidate_name ILIKE '%' || $2 || '%'`

	ResumeProfileDelete = `
		DELETE FROM resume_profiles WHERE id = $1`

	ResumeProfileDeleteByDocID = `
		DELETE FROM resume_profiles WHERE document_id = $1`
)
