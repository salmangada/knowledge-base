DROP INDEX IF EXISTS idx_chunks_unembedded;
ALTER TABLE chunks DROP COLUMN IF EXISTS embedded;
DROP INDEX IF EXISTS idx_documents_ingest_queue;
ALTER TABLE documents DROP COLUMN IF EXISTS lease_token;
ALTER TABLE documents DROP COLUMN IF EXISTS locked_until;
ALTER TABLE documents DROP COLUMN IF EXISTS next_attempt_at;
ALTER TABLE documents DROP COLUMN IF EXISTS attempts;
ALTER TABLE documents DROP COLUMN IF EXISTS stage;
