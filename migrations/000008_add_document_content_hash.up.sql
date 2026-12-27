-- sha256 of the uploaded file, used to find duplicates. Documents uploaded
-- before this migration keep '' and are not part of duplicate detection.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS content_hash VARCHAR(64) NOT NULL DEFAULT '';

-- A file appears at most once per knowledge base. The upload path checks this
-- first; the index makes two simultaneous uploads of the same file safe.
CREATE UNIQUE INDEX IF NOT EXISTS uq_documents_kb_content_hash
    ON documents (knowledge_base_id, content_hash)
    WHERE deleted_at IS NULL AND content_hash <> '';

-- Finds the same file in the user's other knowledge bases, so its chunks and
-- vectors can be copied instead of parsed and embedded again.
CREATE INDEX IF NOT EXISTS idx_documents_user_content_hash
    ON documents (user_id, content_hash)
    WHERE deleted_at IS NULL AND content_hash <> '';
