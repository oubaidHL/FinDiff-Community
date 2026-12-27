-- Large-table scaling (Tier 1): replaces "duplicate the whole table into
-- snapshot_rows on every snapshot" with one row upserted in place per
-- (database, table, primary key) — storage becomes O(distinct rows) instead
-- of O(rows x snapshots taken), which is what makes monitoring a
-- multi-terabyte table survivable at all. last_seen_snapshot_id lets a scan
-- detect deletes cheaply: any row not touched by the snapshot that just
-- completed (id less than that snapshot's id) was absent from the source
-- table this time around, without ever holding a full set of primary keys
-- in memory.
CREATE TABLE IF NOT EXISTS current_row_state (
    database_id TEXT NOT NULL REFERENCES monitored_databases(id),
    table_name TEXT NOT NULL,
    row_key TEXT NOT NULL,
    row_hash TEXT NOT NULL,
    row_data_json TEXT NOT NULL,
    last_seen_snapshot_id TEXT NOT NULL,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (database_id, table_name, row_key)
);

CREATE INDEX IF NOT EXISTS idx_current_row_state_stale
    ON current_row_state(database_id, table_name, last_seen_snapshot_id);

-- Fast in-database checksum recorded per snapshot (see DBAdapter.
-- TableChecksum) so the next run can skip an entire table scan when nothing
-- changed, without fetching a single row. Independent from checksum_hash
-- (the authoritative SHA-256 TableHash computed from real row data) — a
-- mismatch here always falls back to the real, correct paginated
-- comparison below, so a weak or wrong fast checksum can only cause an
-- unnecessary scan, never a missed change.
ALTER TABLE snapshots ADD COLUMN fast_row_count INTEGER;
ALTER TABLE snapshots ADD COLUMN fast_checksum TEXT;

-- Per-table scan strategy, so a 50-row rate table and a 2-billion-row
-- transaction table in the same database don't have to share one snapshot
-- cadence or scan method:
--   'full'       - keyset-paginated full scan every run (Tier 1 default)
--   'watermark'  - only fetch rows newer than incremental_cursor, using
--                  watermark_column (Tier 2); periodic full reconciliation
--                  still runs to catch deletes
--   'oracle_scn' - Oracle ORA_ROWSCN-based incremental scan (Tier 3)
-- snapshot_interval_seconds overrides the database-level default when set.
-- large_table_ack must be set before a table above the built-in row-count
-- guardrail will be auto-monitored, so pointing FinDiff at an unexpectedly
-- enormous table can't silently start hammering production I/O.
ALTER TABLE table_mappings ADD COLUMN scan_strategy TEXT NOT NULL DEFAULT 'full';
ALTER TABLE table_mappings ADD COLUMN watermark_column TEXT;
ALTER TABLE table_mappings ADD COLUMN incremental_cursor TEXT;
ALTER TABLE table_mappings ADD COLUMN full_reconcile_every_n_runs INTEGER NOT NULL DEFAULT 20;
ALTER TABLE table_mappings ADD COLUMN runs_since_reconcile INTEGER NOT NULL DEFAULT 0;
ALTER TABLE table_mappings ADD COLUMN snapshot_interval_seconds INTEGER;
ALTER TABLE table_mappings ADD COLUMN large_table_ack INTEGER NOT NULL DEFAULT 0;
