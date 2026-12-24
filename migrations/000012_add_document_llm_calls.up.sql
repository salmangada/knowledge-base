-- Model calls made while processing a document (latest run, retries included).
ALTER TABLE documents ADD COLUMN IF NOT EXISTS llm_calls INT NOT NULL DEFAULT 0;
