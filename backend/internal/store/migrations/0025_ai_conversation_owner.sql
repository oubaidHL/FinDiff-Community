-- Who a Copilot conversation belongs to. Conversations from before this column
-- have no owner (NULL); only administrators can still open those.
ALTER TABLE ai_conversations ADD COLUMN user_id TEXT;
CREATE INDEX IF NOT EXISTS idx_ai_conversations_user ON ai_conversations(user_id, updated_at);
