-- A summary of each document, written at ingest from its section summaries
-- ('' until then, and for documents ingested before this migration).
ALTER TABLE documents ADD COLUMN IF NOT EXISTS summary TEXT NOT NULL DEFAULT '';

-- Summaries of a document's sections (runs of consecutive chunks along its
-- headings). Each is saved as soon as it is written, so an interrupted
-- summary stage resumes with the missing ones only.
CREATE TABLE IF NOT EXISTS document_sections (
    document_id VARCHAR(36) NOT NULL,
    seq         INT         NOT NULL,
    title       TEXT        NOT NULL DEFAULT '',
    first_chunk INT         NOT NULL,
    last_chunk  INT         NOT NULL,
    summary     TEXT        NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (document_id, seq)
);
