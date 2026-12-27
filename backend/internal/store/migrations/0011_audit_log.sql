-- Who changed what in FinDiff itself (as opposed to diff_events, which records
-- changes in the monitored databases). One row per mutating API call,
-- including denied attempts, written by the audit middleware.
CREATE TABLE IF NOT EXISTS audit_log (
    id TEXT PRIMARY KEY,
    actor_id TEXT NOT NULL,
    actor_name TEXT NOT NULL,
    method TEXT NOT NULL,
    route TEXT NOT NULL,        -- route pattern, e.g. /api/databases/{id}/groups
    params_json TEXT,           -- URL params, e.g. {"id":"..."}
    body_json TEXT,             -- request body with secrets redacted (JSON bodies only)
    status INTEGER NOT NULL,    -- HTTP status: 2xx applied, 403 denied, etc.
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_log_created ON audit_log(created_at);
CREATE INDEX IF NOT EXISTS idx_audit_log_actor ON audit_log(actor_name, created_at);
