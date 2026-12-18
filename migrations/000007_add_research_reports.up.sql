CREATE TABLE IF NOT EXISTS research_reports (
  id               VARCHAR(36) PRIMARY KEY,
  user_id          VARCHAR(36) NOT NULL,
  query            TEXT        NOT NULL,
  title            TEXT        NOT NULL DEFAULT '',
  preset           VARCHAR(20) NOT NULL,            -- quick | standard | deep
  sources_mode     VARCHAR(10) NOT NULL,            -- web | kb | both
  kb_ids           JSONB       NOT NULL DEFAULT '[]',
  search_provider  VARCHAR(30) NOT NULL DEFAULT '',
  llm_provider     VARCHAR(30) NOT NULL DEFAULT '',
  llm_model        VARCHAR(100) NOT NULL DEFAULT '',
  status           VARCHAR(20) NOT NULL DEFAULT 'queued', -- queued|running|completed|failed|cancelled
  outline          JSONB,
  report_md        TEXT        NOT NULL DEFAULT '',
  sources          JSONB       NOT NULL DEFAULT '[]', -- cited sources after renumbering
  stats            JSONB       NOT NULL DEFAULT '{}', -- searches, pages_read, llm_calls, words, duration_ms
  error            TEXT        NOT NULL DEFAULT '',
  created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  completed_at     TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_research_reports_user ON research_reports(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS research_events (
  report_id   VARCHAR(36) NOT NULL REFERENCES research_reports(id) ON DELETE CASCADE,
  seq         INTEGER     NOT NULL,
  type        VARCHAR(40) NOT NULL,
  data        JSONB       NOT NULL,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (report_id, seq)
);
