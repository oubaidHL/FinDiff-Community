-- Scheduled Drift View checks: compare database A with database B every
-- interval_minutes and alert when drift appears, changes, or is resolved.
CREATE TABLE IF NOT EXISTS drift_watches (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    database_a_id TEXT NOT NULL,
    database_b_id TEXT NOT NULL,
    interval_minutes INTEGER NOT NULL DEFAULT 60,
    enabled INTEGER NOT NULL DEFAULT 1,
    last_run_at DATETIME,
    last_status TEXT NOT NULL DEFAULT 'PENDING',   -- PENDING, OK, DRIFT, ERROR
    last_diff_count INTEGER NOT NULL DEFAULT 0,
    last_summary_json TEXT,
    last_error TEXT,
    last_alerted_signature TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);
