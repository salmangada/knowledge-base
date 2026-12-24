-- Trigram matching for keyword search: a query word that no chunk contains
-- (a typo or a partial word) is matched by similarity instead.
-- pg_trgm is a trusted extension, so the database owner can create it.
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX IF NOT EXISTS idx_chunks_content_trgm ON chunks USING gin (content gin_trgm_ops);
