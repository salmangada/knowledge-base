-- Graph sections, and the end of the "resume" knowledge base type. Resume
-- knowledge bases become normal ones and keep their files; their candidate
-- cards go, and come back when the files are added to a Graph section.
UPDATE knowledge_bases SET type = 'general' WHERE type = 'resume';
DROP TABLE IF EXISTS resume_profiles;

-- A section is a row in knowledge_bases with type = 'graph', so that upload,
-- the ingest queue, limits and delete are shared. This adds its settings.
CREATE TABLE IF NOT EXISTS graph_sections (
    section_id     VARCHAR(36) PRIMARY KEY,           -- knowledge_bases.id
    template       VARCHAR(40) NOT NULL,
    schema         JSONB       NOT NULL,
    schema_version INT         NOT NULL DEFAULT 1,
    link_across    BOOLEAN     NOT NULL DEFAULT TRUE, -- share entities with the owner's other sections
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The real things that mentions point to. Two people can share a name.
CREATE TABLE IF NOT EXISTS graph_entities (
    id         VARCHAR(36) PRIMARY KEY,
    scope      VARCHAR(50) NOT NULL,                  -- 'user:<id>' or 'section:<id>'
    kind       VARCHAR(20) NOT NULL,
    name       TEXT        NOT NULL,
    norm_name  TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_graph_entities_scope ON graph_entities(scope, kind, norm_name);
CREATE INDEX IF NOT EXISTS idx_graph_entities_trgm ON graph_entities USING GIN (norm_name gin_trgm_ops);

-- What identifies an entity for certain; worked out from its mentions' keys.
CREATE TABLE IF NOT EXISTS graph_entity_keys (
    scope     VARCHAR(50) NOT NULL,
    kind      VARCHAR(20) NOT NULL,
    key       TEXT        NOT NULL,                   -- 'email:…', 'doi:…' or 'name:…'
    entity_id VARCHAR(36) NOT NULL,
    PRIMARY KEY (scope, kind, key)
);
CREATE INDEX IF NOT EXISTS idx_graph_entity_keys_entity ON graph_entity_keys(entity_id);

-- What one document says, as written. A merge only changes entity_id.
CREATE TABLE IF NOT EXISTS graph_mentions (
    id          VARCHAR(36) PRIMARY KEY,
    document_id VARCHAR(36) NOT NULL,
    section_id  VARCHAR(36) NOT NULL,
    entity_id   VARCHAR(36) NOT NULL,
    type        VARCHAR(40) NOT NULL,
    raw_name    TEXT        NOT NULL,
    attrs       JSONB       NOT NULL DEFAULT '{}',
    keys        TEXT[]      NOT NULL DEFAULT '{}',    -- with 'same:…' and 'hint:…', which are only hints
    chunk_ids   TEXT[]      NOT NULL DEFAULT '{}',
    matched_by  VARCHAR(20) NOT NULL                  -- new | key | name | shared | model | user
);
CREATE INDEX IF NOT EXISTS idx_graph_mentions_document ON graph_mentions(document_id);
CREATE INDEX IF NOT EXISTS idx_graph_mentions_entity ON graph_mentions(entity_id);
CREATE INDEX IF NOT EXISTS idx_graph_mentions_section ON graph_mentions(section_id, type);
CREATE INDEX IF NOT EXISTS idx_graph_mentions_keys ON graph_mentions USING GIN (keys);

-- One connection read in one document, with the words that show it.
CREATE TABLE IF NOT EXISTS graph_facts (
    id              VARCHAR(36) PRIMARY KEY,
    document_id     VARCHAR(36) NOT NULL,
    section_id      VARCHAR(36) NOT NULL,
    subject_mention VARCHAR(36) NOT NULL REFERENCES graph_mentions(id) ON DELETE CASCADE,
    object_mention  VARCHAR(36) NOT NULL REFERENCES graph_mentions(id) ON DELETE CASCADE,
    type            VARCHAR(60) NOT NULL,
    props           JSONB       NOT NULL DEFAULT '{}',
    dates           TEXT        NOT NULL DEFAULT '',  -- as written
    valid_from      DATE,
    valid_to        DATE,
    ongoing         BOOLEAN     NOT NULL DEFAULT FALSE, -- "since 2021", "2020 - present"
    chunk_id        VARCHAR(36) NOT NULL,
    page            INT         NOT NULL DEFAULT 0,
    quote           TEXT        NOT NULL,
    confidence      REAL        NOT NULL,
    schema_version  INT         NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_graph_facts_document ON graph_facts(document_id);
CREATE INDEX IF NOT EXISTS idx_graph_facts_subject ON graph_facts(subject_mention);
CREATE INDEX IF NOT EXISTS idx_graph_facts_object ON graph_facts(object_mention);

-- Each document's state. in_graph = FALSE waits to be copied to the graph
-- database (removed = TRUE: to be taken out of it).
CREATE TABLE IF NOT EXISTS graph_documents (
    document_id     VARCHAR(36) PRIMARY KEY,
    section_id      VARCHAR(36) NOT NULL,
    subject_mention VARCHAR(36) NOT NULL DEFAULT '',  -- what the file is about
    schema_version  INT         NOT NULL DEFAULT 1,
    in_graph        BOOLEAN     NOT NULL DEFAULT FALSE,
    removed         BOOLEAN     NOT NULL DEFAULT FALSE,
    revision        INT         NOT NULL DEFAULT 1    -- rises with every change to copy
);
CREATE INDEX IF NOT EXISTS idx_graph_documents_section ON graph_documents(section_id);
CREATE INDEX IF NOT EXISTS idx_graph_documents_waiting ON graph_documents(document_id) WHERE NOT in_graph;

-- The result of each model call, so that a retry does not pay for it again.
CREATE TABLE IF NOT EXISTS graph_windows (
    document_id VARCHAR(36) NOT NULL,
    window_no   INT         NOT NULL,
    input_hash  CHAR(64)    NOT NULL,
    result      JSONB       NOT NULL,
    PRIMARY KEY (document_id, window_no)
);

-- "Same or different?", and what an undo of a merge moves back.
CREATE TABLE IF NOT EXISTS graph_match_reviews (
    id             VARCHAR(36) PRIMARY KEY,
    scope          VARCHAR(50) NOT NULL,
    entity_a       VARCHAR(36) NOT NULL,              -- the one kept by a merge
    entity_b       VARCHAR(36) NOT NULL,
    reasons        TEXT[]      NOT NULL DEFAULT '{}',
    status         VARCHAR(20) NOT NULL CHECK (status IN ('open', 'merged', 'separate', 'undone')),
    decided_by     VARCHAR(10) NOT NULL DEFAULT '',   -- user | model
    moved_mentions TEXT[]      NOT NULL DEFAULT '{}',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_graph_match_reviews_scope ON graph_match_reviews(scope, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_graph_match_reviews_a ON graph_match_reviews(entity_a);
CREATE INDEX IF NOT EXISTS idx_graph_match_reviews_b ON graph_match_reviews(entity_b);

-- "This connection is wrong" (hide) or right (confirm). Kept by entity, so it
-- survives reading the file again.
CREATE TABLE IF NOT EXISTS graph_corrections (
    scope          VARCHAR(50) NOT NULL,
    subject_entity VARCHAR(36) NOT NULL,
    type           VARCHAR(60) NOT NULL,
    object_entity  VARCHAR(36) NOT NULL,
    action         VARCHAR(10) NOT NULL CHECK (action IN ('hide', 'confirm')),
    from_review    VARCHAR(36) NOT NULL DEFAULT '',   -- the merge that copied it here
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (subject_entity, type, object_entity)
);
