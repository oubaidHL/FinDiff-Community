-- AI Copilot conversation history: previously every chat question was
-- answered statelessly with no memory of prior turns and nothing persisted
-- past the browser tab. This gives conversations a real lifetime, subject
-- to a configurable retention window (internal/retention/ai_retention.go)
-- that also covers uploaded files — see ai_attachments below.
CREATE TABLE IF NOT EXISTS ai_conversations (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL DEFAULT '',
    database_id TEXT REFERENCES monitored_databases(id),
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS ai_messages (
    id TEXT PRIMARY KEY,
    conversation_id TEXT NOT NULL REFERENCES ai_conversations(id),
    role TEXT CHECK(role IN ('user', 'assistant')) NOT NULL,
    content TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Uploaded file content is never stored in SQLite (a 100MB blob would bloat
-- the app's own database); storage_path points at a file under the data
-- directory instead, named by this row's own id so it can't collide.
CREATE TABLE IF NOT EXISTS ai_attachments (
    id TEXT PRIMARY KEY,
    conversation_id TEXT NOT NULL REFERENCES ai_conversations(id),
    message_id TEXT REFERENCES ai_messages(id),
    filename TEXT NOT NULL,
    content_type TEXT NOT NULL DEFAULT '',
    size_bytes INTEGER NOT NULL,
    storage_path TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_ai_messages_conversation ON ai_messages(conversation_id, created_at);
CREATE INDEX IF NOT EXISTS idx_ai_conversations_updated ON ai_conversations(updated_at);
CREATE INDEX IF NOT EXISTS idx_ai_attachments_conversation ON ai_attachments(conversation_id);
