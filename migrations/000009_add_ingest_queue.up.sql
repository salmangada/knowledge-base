-- Durable ingestion: documents double as the job queue.
--   stage           last finished pipeline stage: '' (none), 'parsed',
--                   'enriched', 'embedded'. A retry resumes after it.
--   attempts        how many times a worker claimed the document.
--   next_attempt_at earliest time a pending document may be claimed (backoff).
--   locked_until    lease end of the worker processing it; once passed,
--                   another worker may take it over (crash or restart).
--   lease_token     identifies the current claim; status and stage writes
--                   must match it, so a worker that lost its lease cannot
--                   overwrite the new owner's progress.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS stage VARCHAR(20) NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS attempts INT NOT NULL DEFAULT 0;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS next_attempt_at TIMESTAMPTZ;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS locked_until TIMESTAMPTZ;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS lease_token VARCHAR(36) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_documents_ingest_queue
    ON documents (created_at)
    WHERE deleted_at IS NULL AND status IN ('pending', 'processing');

-- Whether a chunk's vector is stored, so an interrupted embedding resumes
-- with the chunks still missing. Chunks that existed before this migration
-- belong to finished documents, so the column starts true for them; new rows
-- default to false.
ALTER TABLE chunks ADD COLUMN IF NOT EXISTS embedded BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE chunks ALTER COLUMN embedded SET DEFAULT false;

CREATE INDEX IF NOT EXISTS idx_chunks_unembedded
    ON chunks (document_id, chunk_index)
    WHERE NOT embedded;
