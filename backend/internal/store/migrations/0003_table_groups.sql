-- Table Groups: lets a user cluster related tables (e.g. everything behind
-- a "Loan Origination" module, tables linked by foreign keys) into one named
-- unit in Schema Manager, distinct from category_position (a loose label).
CREATE TABLE IF NOT EXISTS table_groups (
    id TEXT PRIMARY KEY,
    database_id TEXT NOT NULL REFERENCES monitored_databases(id),
    name TEXT NOT NULL,
    description TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(database_id, name)
);

ALTER TABLE table_mappings ADD COLUMN group_id TEXT REFERENCES table_groups(id);

CREATE INDEX IF NOT EXISTS idx_table_mappings_group ON table_mappings(group_id);
