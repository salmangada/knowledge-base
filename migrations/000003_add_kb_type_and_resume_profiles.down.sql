DROP TABLE IF EXISTS resume_profiles;
DROP INDEX IF EXISTS idx_knowledge_bases_type;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS type;
