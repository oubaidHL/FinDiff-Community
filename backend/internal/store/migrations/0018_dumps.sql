-- Dumps: portable logical exports/imports of monitored databases.
--
-- Importing WRITES to a database, so it is opt-in per database through its own
-- write-capable connection string. Empty means import is disabled; the
-- monitoring connection (meant to be read-only) is never used to write.
ALTER TABLE monitored_databases ADD COLUMN import_connection_string_encrypted TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS dump_jobs (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,                      -- export, import, upload
    database_id TEXT NOT NULL DEFAULT '',    -- source (export) or target (import)
    database_name TEXT NOT NULL DEFAULT '',  -- kept so history survives deleting the database
    engine_type TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,                    -- queued, running, succeeded, failed, cancelled
    options_json TEXT NOT NULL DEFAULT '{}',
    tables_total INTEGER NOT NULL DEFAULT 0,
    tables_done INTEGER NOT NULL DEFAULT 0,
    rows_done INTEGER NOT NULL DEFAULT 0,
    current_table TEXT NOT NULL DEFAULT '',
    file_name TEXT NOT NULL DEFAULT '',      -- relative to the dumps directory; empty for imports
    file_bytes INTEGER NOT NULL DEFAULT 0,
    source_job_id TEXT NOT NULL DEFAULT '',  -- import: the dump it loaded
    schedule_id TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    error TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    started_at DATETIME,
    finished_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_dump_jobs_db ON dump_jobs(database_id, created_at);

CREATE TABLE IF NOT EXISTS dump_job_logs (
    job_id TEXT NOT NULL,
    seq INTEGER NOT NULL,
    ts DATETIME NOT NULL,
    level TEXT NOT NULL,                     -- info, warn, error
    message TEXT NOT NULL,
    PRIMARY KEY (job_id, seq)
);

CREATE TABLE IF NOT EXISTS dump_schedules (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,                      -- export, import
    database_id TEXT NOT NULL,               -- export: source. import: target
    source_database_id TEXT NOT NULL DEFAULT '', -- import: load the latest export of this database
    options_json TEXT NOT NULL DEFAULT '{}',
    interval_minutes INTEGER NOT NULL,
    keep_last INTEGER NOT NULL DEFAULT 7,    -- export retention; 0 = keep all
    enabled INTEGER NOT NULL DEFAULT 1,
    next_run_at DATETIME NOT NULL,
    last_run_at DATETIME,
    last_job_id TEXT NOT NULL DEFAULT '',
    last_status TEXT NOT NULL DEFAULT 'PENDING',
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS dump_shares (
    id TEXT PRIMARY KEY,
    job_id TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,         -- the token itself is shown once and never stored
    recipient_email TEXT NOT NULL DEFAULT '',
    expires_at DATETIME NOT NULL,
    max_downloads INTEGER NOT NULL DEFAULT 1,
    downloads INTEGER NOT NULL DEFAULT 0,
    code_hash TEXT NOT NULL DEFAULT '',      -- one-time emailed code (recipient confirmation)
    code_expires_at DATETIME,
    code_attempts INTEGER NOT NULL DEFAULT 0,
    revoked_at DATETIME,
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_dump_shares_job ON dump_shares(job_id);
