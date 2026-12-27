-- Editors may ask for a dump to be shared; an admin approves or rejects.
CREATE TABLE IF NOT EXISTS dump_share_requests (
    id TEXT PRIMARY KEY,
    job_id TEXT NOT NULL,
    requested_by TEXT NOT NULL,
    reason TEXT NOT NULL,
    ttl_hours INTEGER NOT NULL DEFAULT 24,
    max_downloads INTEGER NOT NULL DEFAULT 1,
    recipient_email TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending',      -- pending, approved, rejected, cancelled
    decided_by TEXT NOT NULL DEFAULT '',
    decided_at DATETIME,
    decision_note TEXT NOT NULL DEFAULT '',
    share_id TEXT NOT NULL DEFAULT '',
    link_encrypted TEXT NOT NULL DEFAULT '',     -- the link for the requester, wiped once revealed
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_share_requests_status ON dump_share_requests(status, created_at);
