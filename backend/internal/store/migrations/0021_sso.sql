-- Single sign-on: an account can be tied to an identity provider subject.
-- Local accounts keep auth_source = 'local' and an empty external_id.
ALTER TABLE users ADD COLUMN auth_source TEXT NOT NULL DEFAULT 'local';
ALTER TABLE users ADD COLUMN external_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_external ON users(auth_source, external_id) WHERE external_id <> '';
