-- What an evaluation ran on, saved when it is created: the golden file's name,
-- its question count, and the names of the knowledge bases it searched (kept
-- so the run still reads correctly after a knowledge base is renamed or
-- deleted).
ALTER TABLE eval_jobs
    ADD COLUMN IF NOT EXISTS dataset_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS query_count INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS kb_names JSONB NOT NULL DEFAULT '[]';
