-- The embedding model of a document's vectors, and whether its owner approved the cost guard.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS embedding_model TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS cost_approved BOOLEAN NOT NULL DEFAULT FALSE;
