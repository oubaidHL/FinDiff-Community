// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Snapshot struct {
	ID           string
	DatabaseID   string
	TableName    string
	ChecksumHash string
	FastRowCount *int64
	FastChecksum *string
	CreatedAt    time.Time
	Legacy       bool // taken by version 1.1.1 or earlier, see legacySQL
}

type SnapshotRow struct {
	ID          string
	SnapshotID  string
	RowKey      string
	RowHash     string
	RowDataJSON string
}

// CreateSnapshot records one snapshot run under a caller-supplied id (rather
// than generating its own) so the streaming scan can know the snapshot's id
// up front and stamp current_row_state.last_seen_snapshot_id with it while
// paginating, before the snapshot row itself is written — see
// diffengine.snapshotTable. fastRowCount/fastChecksum are the in-database
// checksum (nil when the engine doesn't support one, e.g. SQLite) — kept
// separate from checksumHash (the authoritative SHA-256 TableHash) so the
// fast-path pre-check and the real comparison can never be confused with
// each other.
func (s *Store) CreateSnapshot(ctx context.Context, id, databaseID, tableName, checksumHash string, fastRowCount *int64, fastChecksum *string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO snapshots (id, database_id, table_name, checksum_hash, fast_row_count, fast_checksum) VALUES (?, ?, ?, ?, ?, ?)`,
		id, databaseID, tableName, checksumHash, fastRowCount, fastChecksum)
	if err != nil {
		return fmt.Errorf("creating snapshot for %s: %w", tableName, err)
	}
	return nil
}

// GetLatestSnapshot returns the most recent snapshot for a table, or nil if
// none exists yet (e.g. the very first run).
func (s *Store) GetLatestSnapshot(ctx context.Context, databaseID, tableName string) (*Snapshot, error) {
	var sn Snapshot
	var fastRowCount sql.NullInt64
	var fastChecksum sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT id, database_id, table_name, checksum_hash, fast_row_count, fast_checksum, created_at, `+legacySQL("created_at")+`
		FROM snapshots
		WHERE database_id = ? AND table_name = ?
		ORDER BY created_at DESC, rowid DESC
		LIMIT 1`, databaseID, tableName).
		Scan(&sn.ID, &sn.DatabaseID, &sn.TableName, &sn.ChecksumHash, &fastRowCount, &fastChecksum, &sn.CreatedAt, &sn.Legacy)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetching latest snapshot for %s: %w", tableName, err)
	}
	if fastRowCount.Valid {
		sn.FastRowCount = &fastRowCount.Int64
	}
	if fastChecksum.Valid {
		sn.FastChecksum = &fastChecksum.String
	}
	return &sn, nil
}

func (s *Store) GetSnapshotRows(ctx context.Context, snapshotID string) ([]SnapshotRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, snapshot_id, row_key, row_hash, row_data_json FROM snapshot_rows WHERE snapshot_id = ?`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("listing snapshot rows for %s: %w", snapshotID, err)
	}
	defer rows.Close()

	result := make([]SnapshotRow, 0)
	for rows.Next() {
		var r SnapshotRow
		if err := rows.Scan(&r.ID, &r.SnapshotID, &r.RowKey, &r.RowHash, &r.RowDataJSON); err != nil {
			return nil, fmt.Errorf("scanning snapshot row: %w", err)
		}
		result = append(result, r)
	}
	return result, rows.Err()
}
