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
		INSERT INTO documents (id, knowledge_base_id, user_id, title, file_name, file_type, file_size, file_path, status, error_message, chunk_count, content_hash, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`

	// DocLockUserUploads serializes one user's uploads until the transaction
	// ends, so the limit and duplicate checks cannot race each other.
	DocLockUserUploads = `
		SELECT pg_advisory_xact_lock(hashtext('doc-upload:' || $1))`

	DocSelectByKBAndHash = `
		SELECT * FROM documents WHERE knowledge_base_id = $1 AND content_hash = $2 AND deleted_at IS NULL LIMIT 1`

	DocSumSizeByUser = `
		SELECT COALESCE(SUM(file_size), 0) FROM documents WHERE user_id = $1 AND deleted_at IS NULL`

	// DocSelectReadyCopy finds a ready document of the user with the same
	// file contents, other than the document being processed.
	DocSelectReadyCopy = `
		SELECT * FROM documents
		WHERE user_id = $1 AND content_hash = $2 AND content_hash <> '' AND id <> $3
			AND status = 'ready' AND deleted_at IS NULL AND embedding_model = $4
		ORDER BY updated_at DESC
		LIMIT 1`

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

	// DocSetStatusIf is a single atomic compare-and-set on the status. It also
	// resets the ingest state, so the document is processed from the start.
	DocSetStatusIf = `
		UPDATE documents SET status = $1, error_message = '', stage = '', attempts = 0,
			next_attempt_at = NULL, locked_until = NULL, lease_token = '', llm_calls = 0,
			ingest_trace = '[]'::jsonb, updated_at = $2
		WHERE id = $3 AND status = ANY($4) AND deleted_at IS NULL`

	// DocResumeIf queues a document again ($1 = status) if its status is in $4, keeping
	// its progress; resuming from paused approves the cost guard.
	DocResumeIf = `
		UPDATE documents SET status = $1, error_message = '', attempts = 0,
			next_attempt_at = NULL, locked_until = NULL, lease_token = '', updated_at = $2,
			cost_approved = cost_approved OR status = 'paused'
		WHERE id = $3 AND status = ANY($4) AND deleted_at IS NULL`

	// DocStartOver resets a document ($1) for processing from scratch if its status is in $3.
	DocStartOver = `
		WITH old AS (
			SELECT id, status, knowledge_base_id FROM documents
			WHERE id = $1 AND status = ANY($3) AND deleted_at IS NULL
			FOR UPDATE
		), upd AS (
			UPDATE documents d SET status = 'pending', error_message = '', stage = '', attempts = 0,
				next_attempt_at = NULL, locked_until = NULL, lease_token = '', llm_calls = 0,
				ingest_trace = '[]'::jsonb, cost_approved = FALSE, chunk_count = 0, updated_at = $2
			FROM old WHERE d.id = old.id
			RETURNING old.status AS was, old.knowledge_base_id
		), uncount AS (
			UPDATE knowledge_bases k SET doc_count = GREATEST(k.doc_count - 1, 0), updated_at = $2
			FROM upd WHERE k.id = upd.knowledge_base_id AND upd.was = 'ready'
		)
		SELECT COUNT(*) FROM upd`

	// DocRedoSummary queues a ready document ($1) to be summarized again, removing its summaries.
	DocRedoSummary = `
		WITH old AS (
			SELECT id, knowledge_base_id FROM documents
			WHERE id = $1 AND status = 'ready' AND deleted_at IS NULL
			FOR UPDATE
		), upd AS (
			UPDATE documents d SET status = 'pending', stage = 'embedded', summary = '', error_message = '',
				attempts = 0, next_attempt_at = NULL, locked_until = NULL, lease_token = '', updated_at = $2
			FROM old WHERE d.id = old.id
			RETURNING old.knowledge_base_id
		), uncount AS (
			UPDATE knowledge_bases k SET doc_count = GREATEST(k.doc_count - 1, 0), updated_at = $2
			FROM upd WHERE k.id = upd.knowledge_base_id
		), sections AS (
			DELETE FROM document_sections WHERE document_id = $1 AND EXISTS (SELECT 1 FROM upd)
		)
		SELECT COUNT(*) FROM upd`

	// DocPause pauses a queued or running document ($1) with a reason ($2).
	DocPause = `
		UPDATE documents SET status = 'paused', error_message = $2, next_attempt_at = NULL,
			locked_until = NULL, lease_token = '', updated_at = now()
		WHERE id = $1 AND status IN ('pending', 'processing') AND deleted_at IS NULL`

	// DocPauseIngest is the worker pausing the document it holds ($3 = reason).
	DocPauseIngest = `
		UPDATE documents SET status = 'paused', error_message = $3, next_attempt_at = NULL,
			locked_until = NULL, lease_token = '', updated_at = now()
		WHERE ` + leaseHeld

	DocSetEmbeddingModel = `
		UPDATE documents SET embedding_model = $3 WHERE ` + leaseHeld

	// DocClaimNext takes the oldest document that is pending and due, or
	// processing with an expired lease (its worker died), and leases it to
	// the caller. SKIP LOCKED lets several workers claim at once without
	// waiting on each other. $3 > 0 skips users who already have that many
	// documents processing, so one user's large upload cannot hold every
	// worker.
	DocClaimNext = `
		UPDATE documents SET status = 'processing', lease_token = $1,
			locked_until = now() + make_interval(secs => $2::double precision),
			attempts = attempts + 1, updated_at = now()
		WHERE id = (
			SELECT id FROM documents
			WHERE deleted_at IS NULL
				AND ((status = 'pending' AND (next_attempt_at IS NULL OR next_attempt_at <= now()))
					OR (status = 'processing' AND (locked_until IS NULL OR locked_until < now())))
				AND ($3 <= 0 OR user_id NOT IN (
					SELECT user_id FROM documents
					WHERE status = 'processing' AND deleted_at IS NULL AND locked_until >= now()
					GROUP BY user_id HAVING COUNT(*) >= $3))
			ORDER BY created_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1)
		RETURNING *`

	// leaseHeld is the condition every write by a worker must meet: it still
	// holds the lease ($1 = id, $2 = lease token) and the document exists.
	leaseHeld = `id = $1 AND lease_token = $2 AND status = 'processing' AND deleted_at IS NULL`

	DocRenewLease = `
		UPDATE documents SET locked_until = now() + make_interval(secs => $3::double precision)
		WHERE ` + leaseHeld

	DocSetStage = `
		UPDATE documents SET stage = $3, updated_at = now() WHERE ` + leaseHeld

	// DocCompleteIngest marks the document ready and counts it in its
	// knowledge base in one statement, so the count cannot drift.
	DocCompleteIngest = `
		WITH done AS (
			UPDATE documents SET status = 'ready', error_message = $4, chunk_count = $3,
				locked_until = NULL, lease_token = '', next_attempt_at = NULL, updated_at = now()
			WHERE ` + leaseHeld + `
			RETURNING knowledge_base_id
		), counted AS (
			UPDATE knowledge_bases SET doc_count = doc_count + 1, updated_at = now()
			WHERE id IN (SELECT knowledge_base_id FROM done) AND deleted_at IS NULL
			RETURNING id
		)
		SELECT COUNT(*) FROM done`

	DocRetryIngest = `
		UPDATE documents SET status = 'pending', error_message = $3,
			next_attempt_at = now() + make_interval(secs => $4::double precision),
			locked_until = NULL, lease_token = '', updated_at = now()
		WHERE ` + leaseHeld

	DocFailIngest = `
		UPDATE documents SET status = 'failed', error_message = $3,
			locked_until = NULL, lease_token = '', next_attempt_at = NULL, updated_at = now()
		WHERE ` + leaseHeld

	// DocReleaseIngest hands a document back on shutdown; the interrupted
	// attempt does not count.
	DocReleaseIngest = `
		UPDATE documents SET status = 'pending', attempts = GREATEST(attempts - 1, 0),
			next_attempt_at = NULL, locked_until = NULL, lease_token = '', updated_at = now()
		WHERE ` + leaseHeld

	DocCountQueued = `
		SELECT COUNT(*) FROM documents WHERE deleted_at IS NULL AND status IN ('pending', 'processing')`

	// DocAppendIngestStep appends a step ($3) to a leased document's trace, keeping the last $4.
	DocAppendIngestStep = `
		UPDATE documents SET ingest_trace =
			(CASE WHEN jsonb_array_length(ingest_trace) >= $4 THEN ingest_trace - 0 ELSE ingest_trace END)
			|| jsonb_build_array($3::jsonb)
		WHERE ` + leaseHeld

	// DocAddLLMCalls adds model calls to a document's count.
	DocAddLLMCalls = `
		UPDATE documents SET llm_calls = llm_calls + $2 WHERE id = $1`

	DocSoftDelete = `
		UPDATE documents SET deleted_at = $1 WHERE id = $2`

	// DocSelectAllByKB lists every document of a knowledge base, in any status.
	DocSelectAllByKB = `
		SELECT * FROM documents WHERE knowledge_base_id = $1 AND deleted_at IS NULL ORDER BY created_at`

	// DocSelectInDeletedKBs finds documents whose knowledge base was deleted
	// but which still have data: not yet deleted themselves, or deleted with
	// chunks left behind (a delete that stopped halfway).
	DocSelectInDeletedKBs = `
		SELECT d.* FROM documents d
		JOIN knowledge_bases k ON k.id = d.knowledge_base_id
		WHERE k.deleted_at IS NOT NULL
			AND (d.deleted_at IS NULL OR EXISTS (SELECT 1 FROM chunks c WHERE c.document_id = d.id))
		ORDER BY d.created_at
		LIMIT $1`
)

// Chunk queries
// ChunkCountProgress counts a document's chunks, embedded chunks and chunks with questions.
const ChunkCountProgress = `
	SELECT COUNT(*) AS total,
		COUNT(*) FILTER (WHERE embedded) AS embedded,
		COUNT(*) FILTER (WHERE metadata ? 'questions') AS with_questions
	FROM chunks WHERE document_id = $1`

// chunkPageFilter matches a document's chunks ($1) whose text contains $2
// (an escaped ILIKE pattern body); an empty $2 matches all.
const chunkPageFilter = `document_id = $1 AND ($2 = '' OR content ILIKE '%' || $2 || '%' ESCAPE '\')`

// ChunkSelectPage is one page of a document's chunks in order: $3 is the
// limit, $4 the offset.
const ChunkSelectPage = `
	SELECT ` + chunkSelectColumns + ` FROM chunks WHERE ` + chunkPageFilter + `
	ORDER BY chunk_index LIMIT $3 OFFSET $4`

// ChunkCountPage counts the chunks ChunkSelectPage pages through.
const ChunkCountPage = `SELECT COUNT(*) FROM chunks WHERE ` + chunkPageFilter

const chunkSelectColumns = "id, document_id, knowledge_base_id, content, chunk_index, token_count, metadata, prev_chunk_id, next_chunk_id, embedded, created_at"

// chunkSelectColumnsC is chunkSelectColumns qualified with the alias "c", for
// queries that join documents.
const chunkSelectColumnsC = "c.id, c.document_id, c.knowledge_base_id, c.content, c.chunk_index, c.token_count, c.metadata, c.prev_chunk_id, c.next_chunk_id, c.embedded, c.created_at"

// searchableDocJoin limits chunks to documents that finished processing and
// were not deleted, so search never shows half-indexed or deleted documents.
const searchableDocJoin = `
		JOIN documents d ON d.id = c.document_id AND d.status = 'ready' AND d.deleted_at IS NULL`

const (
	ChunkInsert = `
		INSERT INTO chunks (id, document_id, knowledge_base_id, content, chunk_index, token_count, metadata, prev_chunk_id, next_chunk_id, embedded, created_at)
		VALUES (:id, :document_id, :knowledge_base_id, :content, :chunk_index, :token_count, :metadata, :prev_chunk_id, :next_chunk_id, :embedded, :created_at)`

	ChunkSelectByID = `
		SELECT ` + chunkSelectColumns + ` FROM chunks WHERE id = $1`

	ChunkSelectByDocID = `
		SELECT ` + chunkSelectColumns + ` FROM chunks WHERE document_id = $1 ORDER BY chunk_index ASC`

	ChunkSelectByIDs = `
		SELECT ` + chunkSelectColumns + ` FROM chunks WHERE id IN (?)`

	ChunkSelectSearchableByIDs = `
		SELECT ` + chunkSelectColumnsC + ` FROM chunks c` + searchableDocJoin + `
		WHERE c.id IN (?)`

	ChunkSelectUnembedded = `
		SELECT ` + chunkSelectColumns + ` FROM chunks
		WHERE document_id = $1 AND NOT embedded
		ORDER BY chunk_index ASC
		LIMIT $2`

	ChunkMarkEmbedded = `
		UPDATE chunks SET embedded = true WHERE id = ANY($1)`

	// ChunkResetEmbedded marks all of a document's chunks as not embedded.
	ChunkResetEmbedded = `
		UPDATE chunks SET embedded = false WHERE document_id = $1 AND embedded`

	// ChunkUpdateMetadata sets each chunk's metadata from two parallel arrays.
	ChunkUpdateMetadata = `
		UPDATE chunks c SET metadata = v.metadata::jsonb
		FROM unnest($1::text[], $2::text[]) AS v(id, metadata)
		WHERE c.id = v.id`

	ChunkDeleteByDocID = `
		DELETE FROM chunks WHERE document_id = $1`

	// ChunkSelectWindows returns, for every chunk ID in $1, the chunks of the
	// same document whose chunk_index is within $2 of it. Overlapping windows
	// return each chunk once (IN de-duplicates). Positions come from the hit
	// rows themselves, so the caller needs no chunk_index of its own. The
	// BETWEEN self-join is a range scan on idx_chunks_doc_chunk_index; a
	// generate_series form made the planner scan the whole table.
	ChunkSelectWindows = `
		SELECT ` + chunkSelectColumnsC + ` FROM chunks c
		WHERE c.id IN (
			SELECT n.id FROM chunks h
			JOIN chunks n ON n.document_id = h.document_id
				AND n.chunk_index BETWEEN h.chunk_index - $2 AND h.chunk_index + $2
			WHERE h.id = ANY($1))
		ORDER BY c.document_id, c.chunk_index`

	// ChunkUnknownTerms keeps the words of $1 that no searchable chunk of the
	// knowledge bases $2 contains (after stemming); stop words are dropped.
	ChunkUnknownTerms = `
		SELECT t FROM unnest($1::text[]) AS t
		WHERE numnode(plainto_tsquery('english', t)) > 0
			AND NOT EXISTS (
				SELECT 1 FROM chunks c` + searchableDocJoin + `
				WHERE c.knowledge_base_id = ANY($2)
					AND c.search_vector @@ plainto_tsquery('english', t))`

	// ChunkFullTextSearch matches chunks containing ANY of the query's words
	// (websearch_to_tsquery alone requires all of them, so "what is X used
	// for" missed chunks without "use"); ts_rank puts chunks matching more
	// words first. A query with a negation ("-word") keeps the AND form,
	// since OR-ing a negation matches almost everything. $5 adds compound
	// spellings of adjacent words ("big table" -> bigtable), as a to_tsquery
	// OR list built by keywordCompounds.
	ChunkFullTextSearch = `
		WITH q AS (` + keywordQuery + `)
		SELECT ` + rankedChunkColumns + `
		FROM q, chunks c` + searchableDocJoin + `
		WHERE c.search_vector @@ q.tsq
			AND c.knowledge_base_id = ANY($2)
			AND (cardinality($4::text[]) = 0 OR c.document_id = ANY($4))
		ORDER BY rank DESC, c.chunk_index, c.document_id
		LIMIT $3`

	// ChunkRareNames keeps the names of $1 that 1 to $3 chunks of the
	// knowledge bases $2 contain.
	ChunkRareNames = `
		SELECT t FROM unnest($1::text[]) AS t
		WHERE numnode(phraseto_tsquery('english', t)) > 0
			AND (SELECT count(*) FROM (
				SELECT 1 FROM chunks c` + searchableDocJoin + `
				WHERE c.knowledge_base_id = ANY($2)
					AND c.search_vector @@ phraseto_tsquery('english', t)
				LIMIT $3 + 1) AS found) BETWEEN 1 AND $3`

	// ChunkNameSearch ranks the chunks containing any name of $6 the way
	// ChunkFullTextSearch ranks its matches.
	ChunkNameSearch = `
		WITH q AS (` + keywordQuery + `),
		n AS (SELECT string_agg('(' || phraseto_tsquery('english', t)::text || ')', ' | ')::tsquery AS tsq
			FROM unnest($6::text[]) AS t)
		SELECT ` + rankedChunkColumns + `
		FROM q, n, chunks c` + searchableDocJoin + `
		WHERE c.search_vector @@ n.tsq
			AND c.knowledge_base_id = ANY($2)
			AND (cardinality($4::text[]) = 0 OR c.document_id = ANY($4))
		ORDER BY rank DESC, c.chunk_index, c.document_id
		LIMIT $3`

	// keywordQuery turns the question $1 and the compounds $5 into q.tsq.
	keywordQuery = `
			SELECT CASE WHEN strpos(w::text, '!') > 0 THEN w
			            ELSE replace(w::text, ' & ', ' | ')::tsquery END
			       || to_tsquery('english', $5) AS tsq
			FROM websearch_to_tsquery('english', $1) AS w`

	rankedChunkColumns = `c.id, c.document_id, c.knowledge_base_id, c.content, c.chunk_index, c.token_count, c.metadata, c.created_at,
			ts_rank('{0.1, 0.1, 0.1, 0.1}', c.search_vector, q.tsq) AS rank`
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
	// MessageInsert saves nothing when the session, or the question the message
	// replies to, was deleted meanwhile.
	MessageInsert = `
		INSERT INTO messages (id, session_id, role, content, "references", status, created_at, reply_to, tool_calls)
		SELECT $1, $2::text, $3, $4, $5::jsonb, $6, $7::timestamptz, NULLIF($8::text, ''), $9::jsonb
		WHERE EXISTS (SELECT 1 FROM sessions WHERE id = $2::text AND deleted_at IS NULL)
		  AND ($8::text = '' OR EXISTS (SELECT 1 FROM messages WHERE id = $8::text))`

	MessageSelectBySession = `
		SELECT m.id, m.session_id, m.role, m.content, m."references", m.status, m.created_at, m.tool_calls,
		       COALESCE(m.reply_to, '') AS reply_to, COALESCE(f.rating, '') AS rating
		FROM messages m LEFT JOIN message_feedback f ON f.message_id = m.id
		WHERE m.session_id = $1 ORDER BY m.created_at DESC LIMIT $2`

	// MessageDeleteLastQuestion deletes question $1 of session $2, and with it
	// its answer, unless a later question exists.
	MessageDeleteLastQuestion = `
		DELETE FROM messages q
		WHERE q.id = $1 AND q.session_id = $2 AND q.role = 'user'
		  AND NOT EXISTS (SELECT 1 FROM messages n
		                  WHERE n.session_id = q.session_id AND n.role = 'user' AND n.created_at > q.created_at)`

	MessageDeleteBySessionID = `
		WITH feedback AS (DELETE FROM message_feedback WHERE session_id = $1)
		DELETE FROM messages WHERE session_id = $1`
)

// Feedback and golden question queries
const (
	// FeedbackUpsert rates answer $2 for its owner $1; no row when it is not
	// an answer in one of the user's chats.
	FeedbackUpsert = `
		INSERT INTO message_feedback (message_id, user_id, session_id, rating, reason, question, answer, knowledge_base_ids)
		SELECT a.id, s.user_id, s.id, $3, $4, COALESCE(q.content, ''), a.content,
		       ARRAY(SELECT DISTINCT d.knowledge_base_id
		             FROM jsonb_array_elements(CASE jsonb_typeof(a."references") WHEN 'array' THEN a."references" ELSE '[]' END) r
		             JOIN documents d ON d.id = r->>'document_id'
		             WHERE d.user_id = s.user_id)
		FROM messages a
		JOIN sessions s ON s.id = a.session_id AND s.user_id = $1 AND s.deleted_at IS NULL
		LEFT JOIN messages q ON q.id = a.reply_to
		WHERE a.id = $2 AND a.role = 'assistant'
		ON CONFLICT (message_id) DO UPDATE SET rating = EXCLUDED.rating, reason = EXCLUDED.reason, updated_at = NOW()`

	FeedbackDelete = `
		DELETE FROM message_feedback WHERE user_id = $1 AND message_id = $2`

	FeedbackSelectToReview = `
		SELECT message_id, rating, reason, question, answer, knowledge_base_ids, updated_at
		FROM message_feedback
		WHERE user_id = $1 AND rating = 'down' AND reviewed_at IS NULL
		ORDER BY updated_at DESC LIMIT 100`

	// GoldenInsertFromFeedback adds a question on the knowledge bases the rated
	// answer used and marks the feedback reviewed.
	GoldenInsertFromFeedback = `
		WITH reviewed AS (
			UPDATE message_feedback SET reviewed_at = NOW()
			WHERE user_id = $2 AND message_id = $5
			RETURNING knowledge_base_ids)
		INSERT INTO golden_questions (id, user_id, query, evidence, knowledge_base_ids)
		SELECT $1, $2, $3, $4, knowledge_base_ids FROM reviewed
		RETURNING knowledge_base_ids, created_at`

	GoldenSelectByUser = `
		SELECT id, user_id, query, knowledge_base_ids, evidence, created_at
		FROM golden_questions WHERE user_id = $1 ORDER BY created_at DESC`

	GoldenDelete = `
		DELETE FROM golden_questions WHERE user_id = $1 AND id = $2`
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
