// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"strings"
)

// RowState is the current known state of one row, keyed by (database,
// table, primary key) — see internal/adapters/common.RowKey. Unlike the old
// snapshot_rows table, there is exactly one RowState per live row
// regardless of how many snapshots have run: a snapshot updates it in
// place instead of duplicating it, which is what keeps local storage
// bounded by table size rather than by table size times snapshot count.
type RowState struct {
	DatabaseID         string
	TableName          string
	RowKey             string
	RowHash            string
	RowDataJSON        string
	LastSeenSnapshotID string
	Legacy             bool // read by version 1.1.1 or earlier, see legacySQL
}

// legacySQL is true for what was stored before migration 0026, or in the same second: a new version
// waits a few seconds before its first scan.
func legacySQL(column string) string {
	return column + ` <= COALESCE((SELECT value FROM app_settings WHERE key = 'exact_since'), '')`
}

// RowChanges is one page of a scan.
type RowChanges struct {
	Rows        []RowState
	DeletedKeys []string
	Events      []DiffEvent
	// Distrust is a snapshot whose quick checksum is forgotten: it describes the rows as they were
	// before this change, so it must not say "unchanged" when a value goes back.
	Distrust string
	// TakenFromCopy are rows of the by-content copy (see copy_repo.go) that Rows or Events replace.
	TakenFromCopy []string
}

// ApplyRowChanges writes one page of a scan in one transaction: the new state
// of its rows, the rows that are gone, and the diff events that report both.
// Keeping them together is what guarantees that FinDiff never takes over a new
// value without also recording that it changed. Called once per page, so a table
// with a billion rows never requires a billion-row transaction.
func (s *Store) ApplyRowChanges(ctx context.Context, databaseID, tableName string, ch RowChanges) error {
	if len(ch.Rows) == 0 && len(ch.DeletedKeys) == 0 && len(ch.Events) == 0 && len(ch.TakenFromCopy) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting row state transaction: %w", err)
	}
	defer tx.Rollback()

	upsert, err := tx.PrepareContext(ctx, `
		INSERT INTO current_row_state (database_id, table_name, row_key, row_hash, row_data_json, last_seen_snapshot_id, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(database_id, table_name, row_key) DO UPDATE SET
			row_hash = excluded.row_hash,
			row_data_json = excluded.row_data_json,
			last_seen_snapshot_id = excluded.last_seen_snapshot_id,
			updated_at = CURRENT_TIMESTAMP`)
	if err != nil {
		return fmt.Errorf("preparing row state upsert: %w", err)
	}
	defer upsert.Close()
	for _, r := range ch.Rows {
		if _, err := upsert.ExecContext(ctx, r.DatabaseID, r.TableName, r.RowKey, r.RowHash, r.RowDataJSON, r.LastSeenSnapshotID); err != nil {
			return fmt.Errorf("upserting row state: %w", err)
		}
	}

	del, err := tx.PrepareContext(ctx, `DELETE FROM current_row_state WHERE database_id = ? AND table_name = ? AND row_key = ?`)
	if err != nil {
		return fmt.Errorf("preparing row state delete: %w", err)
	}
	defer del.Close()
	for _, k := range ch.DeletedKeys {
		if _, err := del.ExecContext(ctx, databaseID, tableName, k); err != nil {
			return fmt.Errorf("deleting row state: %w", err)
		}
	}

	if err := dropCopyRows(ctx, tx, ch.TakenFromCopy); err != nil {
		return err
	}
	if ch.Distrust != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE snapshots SET fast_checksum = NULL WHERE id = ?`, ch.Distrust); err != nil {
			return fmt.Errorf("forgetting the quick checksum: %w", err)
		}
	}
	for i := range ch.Events {
		if err := insertDiffEvent(ctx, tx, &ch.Events[i]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// maxKeysPerQuery stays well below SQLite's limit of 32766 variables in one statement.
const maxKeysPerQuery = 10000

// GetRowStatesByKeys looks up the previously-known state for a set of row
// keys — called once per page of a scan (not once per table), so the
// lookup cost is bounded by page size rather than table size.
func (s *Store) GetRowStatesByKeys(ctx context.Context, databaseID, tableName string, keys []string) (map[string]RowState, error) {
	result := make(map[string]RowState, len(keys))
	for start := 0; start < len(keys); start += maxKeysPerQuery {
		if err := s.addRowStates(ctx, databaseID, tableName, keys[start:min(start+maxKeysPerQuery, len(keys))], result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (s *Store) addRowStates(ctx context.Context, databaseID, tableName string, keys []string, result map[string]RowState) error {
	placeholders := make([]byte, 0, len(keys)*2)
	args := make([]interface{}, 0, len(keys)+2)
	args = append(args, databaseID, tableName)
	for i, k := range keys {
		if i > 0 {
			placeholders = append(placeholders, ',')
		}
		placeholders = append(placeholders, '?')
		args = append(args, k)
	}

	query := fmt.Sprintf(`
		SELECT row_key, row_hash, row_data_json, last_seen_snapshot_id, %s
		FROM current_row_state
		WHERE database_id = ? AND table_name = ? AND row_key IN (%s)`, legacySQL("updated_at"), string(placeholders))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("looking up row states: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var r RowState
		if err := rows.Scan(&r.RowKey, &r.RowHash, &r.RowDataJSON, &r.LastSeenSnapshotID, &r.Legacy); err != nil {
			return fmt.Errorf("scanning row state: %w", err)
		}
		r.DatabaseID = databaseID
		r.TableName = tableName
		result[r.RowKey] = r
	}
	return rows.Err()
}

// ListStaleRowStates returns rows that were known before this snapshot run
// but weren't touched by it — i.e. rows deleted from the source table since
// the last successful full scan. Comparing by inequality (not by "less
// than", since snapshot IDs are UUIDs with no sort order) is only safe to
// call after a scan has completed in full: a scan that errors out partway
// must never reach this, or every untouched-because-not-yet-scanned row
// would be misreported as deleted. It returns at most limit rows, so that many
// deletes can be stored in portions; "smaller" and "larger" instead of "not
// equal" let the index find each portion.
func (s *Store) ListStaleRowStates(ctx context.Context, databaseID, tableName, currentSnapshotID string, limit int) ([]RowState, error) {
	const part = `
		SELECT row_key, row_hash, row_data_json, last_seen_snapshot_id
		FROM current_row_state
		WHERE database_id = ? AND table_name = ? AND last_seen_snapshot_id `
	rows, err := s.db.QueryContext(ctx, part+`< ? UNION ALL `+part+`> ? LIMIT ?`,
		databaseID, tableName, currentSnapshotID, databaseID, tableName, currentSnapshotID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing stale row states: %w", err)
	}
	defer rows.Close()

	result := make([]RowState, 0)
	for rows.Next() {
		var r RowState
		if err := rows.Scan(&r.RowKey, &r.RowHash, &r.RowDataJSON, &r.LastSeenSnapshotID); err != nil {
			return nil, fmt.Errorf("scanning stale row state: %w", err)
		}
		r.DatabaseID = databaseID
		r.TableName = tableName
		result = append(result, r)
	}
	return result, rows.Err()
}

// HasRowStates reports whether any row of a table is known by its key.
func (s *Store) HasRowStates(ctx context.Context, databaseID, tableName string) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM current_row_state WHERE database_id = ? AND table_name = ?)`, databaseID, tableName).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("looking for row states: %w", err)
	}
	return has, nil
}

// HasRowStatesOf reports whether any row of a table was last seen by the given snapshot.
func (s *Store) HasRowStatesOf(ctx context.Context, databaseID, tableName, snapshotID string) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM current_row_state WHERE database_id = ? AND table_name = ? AND last_seen_snapshot_id = ?)`, databaseID, tableName, snapshotID).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("looking for row states: %w", err)
	}
	return has, nil
}

// CountRowStatesOf counts the rows of a table that were last seen by the given snapshot.
func (s *Store) CountRowStatesOf(ctx context.Context, databaseID, tableName, snapshotID string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM current_row_state WHERE database_id = ? AND table_name = ? AND last_seen_snapshot_id = ?`, databaseID, tableName, snapshotID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting row states: %w", err)
	}
	return n, nil
}

// HasLegacyRowStates reports whether any row of a table was read by version 1.1.1 or earlier.
func (s *Store) HasLegacyRowStates(ctx context.Context, databaseID, tableName string) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM current_row_state WHERE database_id = ? AND table_name = ? AND `+legacySQL("updated_at")+`)`, databaseID, tableName).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("looking for row states: %w", err)
	}
	return has, nil
}

// HasRowStatesFrom reports whether a row whose key starts with the given values, each closed by
// \x1f as in common.RowKey, was seen by another snapshot than the given one.
func (s *Store) HasRowStatesFrom(ctx context.Context, databaseID, tableName, keyStart, exceptSnapshotID string) (bool, error) {
	end := strings.TrimSuffix(keyStart, "\x1f") + "\x20"
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM current_row_state WHERE database_id = ? AND table_name = ? AND row_key >= ? AND row_key < ? AND last_seen_snapshot_id <> ?)`,
		databaseID, tableName, keyStart, end, exceptSnapshotID).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("looking for row states: %w", err)
	}
	return has, nil
}

// CountRowStates reports how many rows FinDiff currently tracks for a
// table — used by telemetry/diagnostics, not by the scan algorithm itself.
func (s *Store) CountRowStates(ctx context.Context, databaseID, tableName string) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM current_row_state WHERE database_id = ? AND table_name = ?`,
		databaseID, tableName).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting row states: %w", err)
	}
	return count, nil
}
