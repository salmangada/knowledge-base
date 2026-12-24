DROP INDEX IF EXISTS idx_documents_user_content_hash;
DROP INDEX IF EXISTS uq_documents_kb_content_hash;
ALTER TABLE documents DROP COLUMN IF EXISTS content_hash;
