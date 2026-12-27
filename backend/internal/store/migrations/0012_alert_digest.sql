-- Alerts queued for channels configured with delivery = "digest". A scheduled
-- job (and the manual "send digests now" action) drains each channel's queue
-- into one summary message and deletes the rows only after a successful send.
CREATE TABLE IF NOT EXISTS alert_digest_queue (
    id TEXT PRIMARY KEY,
    channel_id TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_alert_digest_channel ON alert_digest_queue(channel_id, created_at);
