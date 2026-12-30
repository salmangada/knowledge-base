-- One entry per stage run (time, outcome, model calls, details).
ALTER TABLE documents ADD COLUMN IF NOT EXISTS ingest_trace JSONB NOT NULL DEFAULT '[]'::jsonb;
