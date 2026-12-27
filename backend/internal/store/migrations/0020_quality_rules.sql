-- User-defined data-quality rules checked read-only against a monitored database.
CREATE TABLE IF NOT EXISTS quality_rules (
    id TEXT PRIMARY KEY,
    database_id TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    table_name TEXT NOT NULL,
    kind TEXT NOT NULL,                    -- unique, not_null, range
    columns_json TEXT NOT NULL,            -- JSON array of column names
    min_value REAL,
    max_value REAL,
    enabled INTEGER NOT NULL DEFAULT 1,
    last_status TEXT NOT NULL DEFAULT 'PENDING',  -- PENDING, PASS, FAIL, ERROR
    last_count INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    last_run_at DATETIME,
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_quality_rules_db ON quality_rules(database_id);
