-- What the model looked up while it wrote an answer; NULL when not known.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS tool_calls JSONB;
