-- Add type column to knowledge_bases (extensible: "general", "resume", etc.)
ALTER TABLE knowledge_bases ADD COLUMN IF NOT EXISTS type VARCHAR(50) DEFAULT 'general';
CREATE INDEX IF NOT EXISTS idx_knowledge_bases_type ON knowledge_bases(type);

-- Structured resume profiles per document (only used for resume-type KBs)
CREATE TABLE IF NOT EXISTS resume_profiles (
    id VARCHAR(36) PRIMARY KEY,
    document_id VARCHAR(36) NOT NULL UNIQUE,
    knowledge_base_id VARCHAR(36) NOT NULL,
    candidate_name VARCHAR(255) NOT NULL DEFAULT '',
    email VARCHAR(255) DEFAULT '',
    phone VARCHAR(100) DEFAULT '',
    summary TEXT DEFAULT '',
    skills JSONB DEFAULT '[]',
    experience JSONB DEFAULT '[]',
    education JSONB DEFAULT '[]',
    certifications JSONB DEFAULT '[]',
    raw_extracted JSONB DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_resume_profiles_document_id ON resume_profiles(document_id);
CREATE INDEX IF NOT EXISTS idx_resume_profiles_kb_id ON resume_profiles(knowledge_base_id);
CREATE INDEX IF NOT EXISTS idx_resume_profiles_candidate_name ON resume_profiles(candidate_name);
