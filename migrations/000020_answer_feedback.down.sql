DROP TABLE IF EXISTS golden_questions;
DROP TABLE IF EXISTS message_feedback;
ALTER TABLE messages DROP COLUMN IF EXISTS reply_to;
