-- How an answer ended. Messages saved before this were all complete.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS status VARCHAR(20) NOT NULL DEFAULT 'complete'
    CHECK (status IN ('complete', 'stopped', 'failed'));
