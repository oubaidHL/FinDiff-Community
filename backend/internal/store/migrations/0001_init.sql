-- FinDiff local application state schema (SQLite).
-- This stores FinDiff's own metadata/audit trail; it never touches monitored databases.

CREATE TABLE IF NOT EXISTS monitored_databases (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    engine_type TEXT CHECK(engine_type IN ('postgres', 'mariadb', 'mysql', 'mssql', 'oracle', 'sqlite')),
    connection_string_encrypted TEXT NOT NULL,
    snapshot_interval_seconds INTEGER NOT NULL DEFAULT 900,
    is_active INTEGER DEFAULT 1,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS table_mappings (
    id TEXT PRIMARY KEY,
    database_id TEXT REFERENCES monitored_databases(id),
    raw_table_name TEXT NOT NULL,
    business_label TEXT,
    category_position TEXT DEFAULT 'Uncategorized',
    description TEXT,
    is_monitored INTEGER DEFAULT 1,
    is_ai_generated INTEGER DEFAULT 0,
    UNIQUE(database_id, raw_table_name)
);

CREATE TABLE IF NOT EXISTS column_mappings (
    id TEXT PRIMARY KEY,
    table_mapping_id TEXT REFERENCES table_mappings(id),
    raw_column_name TEXT NOT NULL,
    business_label TEXT,
    is_monitored INTEGER DEFAULT 1,
    UNIQUE(table_mapping_id, raw_column_name)
);

CREATE TABLE IF NOT EXISTS snapshots (
    id TEXT PRIMARY KEY,
    database_id TEXT REFERENCES monitored_databases(id),
    table_name TEXT NOT NULL,
    checksum_hash TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS diff_events (
    id TEXT PRIMARY KEY,
    database_id TEXT REFERENCES monitored_databases(id),
    table_name TEXT NOT NULL,
    category_position TEXT,
    change_type TEXT CHECK(change_type IN ('INSERT', 'UPDATE', 'DELETE')),
    row_primary_key TEXT,
    old_values_json TEXT,
    new_values_json TEXT,
    detected_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS app_settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Whole-app diagnostic trail: every module (adapters, scheduler, notify, auth,
-- importexport) emits into this table, giving the AI diagnostic module (Sprint 4)
-- a full-app surface to reason over, not just diff_events.
CREATE TABLE IF NOT EXISTS app_events (
    id TEXT PRIMARY KEY,
    event_type TEXT NOT NULL,
    source_module TEXT NOT NULL,
    severity TEXT CHECK(severity IN ('INFO', 'WARN', 'ERROR')) NOT NULL,
    database_id TEXT REFERENCES monitored_databases(id),
    message TEXT NOT NULL,
    metadata_json TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_diff_events_database_detected ON diff_events(database_id, detected_at);
CREATE INDEX IF NOT EXISTS idx_snapshots_database_table ON snapshots(database_id, table_name, created_at);
CREATE INDEX IF NOT EXISTS idx_app_events_created ON app_events(created_at);
CREATE INDEX IF NOT EXISTS idx_column_mappings_table ON column_mappings(table_mapping_id);
