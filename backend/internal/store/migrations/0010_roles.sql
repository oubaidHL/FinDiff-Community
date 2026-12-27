-- Role-based access control. Before this migration every user had identical
-- powers (including inviting other users), so existing accounts become
-- 'admin' to preserve exactly that behaviour and avoid locking anyone out.
-- Accounts invited afterwards choose a role at creation time.
ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'admin' CHECK(role IN ('viewer', 'editor', 'admin'));
