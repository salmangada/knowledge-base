-- The question an answer belongs to: deleting the question deletes its answer.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS reply_to VARCHAR(36) REFERENCES messages(id) ON DELETE CASCADE;

UPDATE messages a
   SET reply_to = (SELECT q.id FROM messages q
                    WHERE q.session_id = a.session_id AND q.role = 'user' AND q.created_at <= a.created_at
                    ORDER BY q.created_at DESC LIMIT 1)
 WHERE a.role = 'assistant' AND a.reply_to IS NULL;

CREATE INDEX IF NOT EXISTS idx_messages_reply_to ON messages(reply_to);

-- What a user thought of an answer. It keeps a copy of the question and answer,
-- because asking again replaces them.
CREATE TABLE IF NOT EXISTS message_feedback (
    message_id VARCHAR(36) PRIMARY KEY,
    user_id VARCHAR(36) NOT NULL,
    session_id VARCHAR(36) NOT NULL,
    rating VARCHAR(10) NOT NULL CHECK (rating IN ('up', 'down')),
    reason TEXT NOT NULL DEFAULT '',
    question TEXT NOT NULL,
    answer TEXT NOT NULL,
    knowledge_base_ids TEXT[] NOT NULL DEFAULT '{}',
    reviewed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_message_feedback_user ON message_feedback(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_message_feedback_session ON message_feedback(session_id);

-- A user's own evaluation questions, with the text a right passage contains.
CREATE TABLE IF NOT EXISTS golden_questions (
    id VARCHAR(36) PRIMARY KEY,
    user_id VARCHAR(36) NOT NULL,
    query TEXT NOT NULL,
    knowledge_base_ids TEXT[] NOT NULL DEFAULT '{}',
    evidence TEXT[] NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_golden_questions_user ON golden_questions(user_id, created_at DESC);
