-- Nothing previously recorded how long a snapshot scan took or how many
-- rows it actually read from the source, per table, per run — a DBA asked
-- to trust FinDiff against a huge table had to take "it's efficient" on
-- faith. One row per table per snapshot job execution gives a real,
-- queryable footprint instead.
CREATE TABLE scan_runs (
    id TEXT PRIMARY KEY,
    database_id TEXT NOT NULL REFERENCES monitored_databases(id),
    table_name TEXT NOT NULL,
    strategy TEXT NOT NULL,
    rows_scanned INTEGER NOT NULL DEFAULT 0,
    diff_count INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    error_message TEXT,
    started_at DATETIME NOT NULL,
    finished_at DATETIME NOT NULL
);

CREATE INDEX idx_scan_runs_lookup ON scan_runs(database_id, table_name, finished_at);
