-- Optional TOTP two-factor authentication per user.
--   totp_pending_encrypted : secret generated during setup, not yet confirmed
--   totp_secret_encrypted  : confirmed secret, used at login (when totp_enabled = 1)
--   totp_last_step         : last accepted 30s time step, so a code can't be replayed
-- Secrets are encrypted with the master key like other stored credentials.
ALTER TABLE users ADD COLUMN totp_pending_encrypted TEXT;
ALTER TABLE users ADD COLUMN totp_secret_encrypted TEXT;
ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

-- Single-use recovery codes, stored only as bcrypt hashes.
CREATE TABLE IF NOT EXISTS user_recovery_codes (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    code_hash TEXT NOT NULL,
    used_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_recovery_codes_user ON user_recovery_codes(user_id);
