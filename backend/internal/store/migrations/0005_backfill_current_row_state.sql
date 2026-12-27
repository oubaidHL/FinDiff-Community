-- Installs that already had monitoring history before current_row_state
-- existed (0004_scale_engine.sql) would otherwise see every row reported as
-- a spurious INSERT on their first post-upgrade snapshot, since the new
-- streaming scan finds no prior state to compare against. Backfilling from
-- each table's most recent snapshot_rows avoids that one-time false burst.
-- A fresh install has empty snapshots/snapshot_rows tables, so this is a
-- no-op for anyone who hasn't monitored anything yet.
INSERT OR IGNORE INTO current_row_state (database_id, table_name, row_key, row_hash, row_data_json, last_seen_snapshot_id, updated_at)
SELECT s.database_id, s.table_name, sr.row_key, sr.row_hash, sr.row_data_json, s.id, CURRENT_TIMESTAMP
FROM snapshot_rows sr
JOIN snapshots s ON s.id = sr.snapshot_id
WHERE s.id = (
    SELECT s2.id FROM snapshots s2
    WHERE s2.database_id = s.database_id AND s2.table_name = s.table_name
    ORDER BY s2.created_at DESC, s2.rowid DESC
    LIMIT 1
);
