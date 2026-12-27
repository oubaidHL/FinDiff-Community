-- The spec's `snapshots` table records one table-level checksum per
-- snapshot event (a fast "did anything change" signal), but computing
-- row-level INSERT/UPDATE/DELETE diffs requires the actual prior row data to
-- compare against. This table holds that per-row state, one row per
-- (snapshot, row identity) — see internal/adapters/common/pkstrategy.go for
-- how row identity is derived.
CREATE TABLE IF NOT EXISTS snapshot_rows (
    id TEXT PRIMARY KEY,
    snapshot_id TEXT NOT NULL REFERENCES snapshots(id),
    row_key TEXT NOT NULL,
    row_hash TEXT NOT NULL,
    row_data_json TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_snapshot_rows_snapshot ON snapshot_rows(snapshot_id);
CREATE INDEX IF NOT EXISTS idx_snapshot_rows_snapshot_key ON snapshot_rows(snapshot_id, row_key);
