-- Structure (DDL) change detection. schema_baselines holds the last seen
-- shape of each monitored database; schema_changes records each difference
-- found when a scan sees a new shape.
CREATE TABLE IF NOT EXISTS schema_baselines (
    database_id TEXT PRIMARY KEY,
    schema_json TEXT NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS schema_changes (
    id TEXT PRIMARY KEY,
    database_id TEXT NOT NULL,
    table_name TEXT NOT NULL,
    kind TEXT NOT NULL,          -- TABLE_ADDED, TABLE_DROPPED, COLUMN_ADDED, COLUMN_DROPPED, COLUMN_TYPE_CHANGED, PRIMARY_KEY_CHANGED
    column_name TEXT,
    old_value TEXT,
    new_value TEXT,
    detected_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_schema_changes_db ON schema_changes(database_id, detected_at);
