// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// A table without a primary key is remembered as one copy of all its rows (snapshot_rows of its
// newest snapshot), found again by their content. The copy is changed in place and in portions: the
// store has one connection, so a transaction over a whole table would make every other page wait.
// Each portion is right by itself: the rows it changes and the events that report them.
//
// The snapshot's checksum_hash says how far that is. A real hash means the copy is complete.

const (
	// CopyUnfinished: a scan that is changing the copy, or moving it to or from the by-key store
	// (current_row_state), has not come to its end.
	CopyUnfinished = ""
	// CopyFirst: the first copy is still being written, so there is nothing to compare with yet.
	CopyFirst = "first copy"
)

// CopyRow is one row of a copy.
type CopyRow struct {
	ID          string // of the row in the copy, nothing the table knows
	RowKey      string
	RowHash     string
	RowDataJSON string
}

// CopyChanges is one portion of changes to a copy.
type CopyChanges struct {
	Replace []CopyRow // new content for these rows
	Remove  []string
	Add     []SnapshotRow
	Events  []DiffEvent
}

// ListCopyHashes returns up to limit rows of a copy, without their data, that come after the given
// one (the zero CopyRow to start). It pages by key and id and not by rowid, because the nightly
// VACUUM may number the rows anew.
func (s *Store) ListCopyHashes(ctx context.Context, snapshotID string, after CopyRow, limit int) ([]CopyRow, error) {
	return s.copyRows(ctx, `
		SELECT id, row_key, row_hash, '' FROM snapshot_rows
		WHERE snapshot_id = ? AND row_key >= ? AND (row_key > ? OR id > ?) ORDER BY row_key, id LIMIT ?`,
		snapshotID, after.RowKey, after.RowKey, after.ID, limit)
}

// GetCopyRows returns the rows with the given ids, at most maxKeysPerQuery.
func (s *Store) GetCopyRows(ctx context.Context, ids []string) ([]CopyRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	in, args := idList(ids)
	return s.copyRows(ctx, `SELECT id, row_key, row_hash, row_data_json FROM snapshot_rows WHERE id IN (`+in+`)`, args...)
}

func (s *Store) copyRows(ctx context.Context, query string, args ...any) ([]CopyRow, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("reading the copy of a table: %w", err)
	}
	defer rows.Close()
	var out []CopyRow
	for rows.Next() {
		var r CopyRow
		if err := rows.Scan(&r.ID, &r.RowKey, &r.RowHash, &r.RowDataJSON); err != nil {
			return nil, fmt.Errorf("reading the copy of a table: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func idList(ids []string) (placeholders string, args []any) {
	args = make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","), args
}

func dropCopyRows(ctx context.Context, tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	in, args := idList(ids)
	if _, err := tx.ExecContext(ctx, `DELETE FROM snapshot_rows WHERE id IN (`+in+`)`, args...); err != nil {
		return fmt.Errorf("removing rows of a copy: %w", err)
	}
	return nil
}

// ApplyCopyChanges stores one portion, all or nothing. The copy counts as mark until FinishCopy.
func (s *Store) ApplyCopyChanges(ctx context.Context, snapshotID, mark string, ch CopyChanges) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := markCopy(ctx, tx, snapshotID, mark); err != nil {
			return err
		}
		update, err := tx.PrepareContext(ctx, `UPDATE snapshot_rows SET row_key = ?, row_hash = ?, row_data_json = ? WHERE id = ?`)
		if err != nil {
			return err
		}
		defer update.Close()
		for _, r := range ch.Replace {
			if _, err := update.ExecContext(ctx, copyKey+r.RowHash, r.RowHash, r.RowDataJSON, r.ID); err != nil {
				return err
			}
		}
		if err := dropCopyRows(ctx, tx, ch.Remove); err != nil {
			return err
		}
		insert, err := tx.PrepareContext(ctx, `INSERT INTO snapshot_rows (id, snapshot_id, row_key, row_hash, row_data_json) VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer insert.Close()
		for _, r := range ch.Add {
			if _, err := insert.ExecContext(ctx, NewOrderedID(), snapshotID, copyKey+r.RowHash, r.RowHash, r.RowDataJSON); err != nil {
				return err
			}
		}
		for i := range ch.Events {
			if err := insertDiffEvent(ctx, tx, &ch.Events[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// copyKey starts the key of a row without a primary key, see common.RowKey.
const copyKey = "nopk:"

func markCopy(ctx context.Context, tx *sql.Tx, snapshotID, mark string) error {
	_, err := tx.ExecContext(ctx, `UPDATE snapshots SET checksum_hash = ?, fast_checksum = NULL WHERE id = ?`, mark, snapshotID)
	return err
}

// MarkCopy sets the state of a copy, see CopyUnfinished.
func (s *Store) MarkCopy(ctx context.Context, snapshotID, mark string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error { return markCopy(ctx, tx, snapshotID, mark) })
}

// FinishCopy records that the copy now is the table's content, as of now. (Not earlier than it
// was, should the clock have been set back: the newest snapshot is the one that counts.)
func (s *Store) FinishCopy(ctx context.Context, snapshotID, tableHash string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE snapshots SET checksum_hash = ?, created_at = MAX(created_at, CURRENT_TIMESTAMP) WHERE id = ?`, tableHash, snapshotID)
	if err != nil {
		return fmt.Errorf("finishing the copy of a table: %w", err)
	}
	return nil
}

// HasCopyRows reports whether a snapshot holds a copy with at least one row.
func (s *Store) HasCopyRows(ctx context.Context, snapshotID string) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM snapshot_rows WHERE snapshot_id = ?)`, snapshotID).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("looking for the copy of a table: %w", err)
	}
	return has, nil
}

// DropCopy forgets up to limit rows of a copy and returns how many it forgot.
func (s *Store) DropCopy(ctx context.Context, snapshotID string, limit int) (int64, error) {
	return s.affected(s.db.ExecContext(ctx, `
		DELETE FROM snapshot_rows WHERE rowid IN (SELECT rowid FROM snapshot_rows WHERE snapshot_id = ? LIMIT ?)`, snapshotID, limit))
}

// DropRowStates forgets up to limit rows known by key and returns how many it forgot.
func (s *Store) DropRowStates(ctx context.Context, databaseID, tableName string, limit int) (int64, error) {
	return s.affected(s.db.ExecContext(ctx, `
		DELETE FROM current_row_state WHERE rowid IN (SELECT rowid FROM current_row_state WHERE database_id = ? AND table_name = ? LIMIT ?)`, databaseID, tableName, limit))
}

func (s *Store) affected(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, fmt.Errorf("forgetting rows: %w", err)
	}
	return res.RowsAffected()
}

// MoveStatesToCopy moves up to limit rows known by key into the copy of a snapshot, for a table that
// lost its primary key, and returns how many it moved.
func (s *Store) MoveStatesToCopy(ctx context.Context, databaseID, tableName, snapshotID string, limit int) (moved int64, err error) {
	const portion = ` FROM current_row_state WHERE rowid IN (SELECT rowid FROM current_row_state WHERE database_id = ? AND table_name = ? ORDER BY rowid LIMIT ?)`
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if err := markCopy(ctx, tx, snapshotID, CopyUnfinished); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO snapshot_rows (id, snapshot_id, row_key, row_hash, row_data_json)
			SELECT ? || rowid, ?, ? || row_hash, row_hash, row_data_json`+portion,
			NewOrderedID()+"-", snapshotID, copyKey, databaseID, tableName, limit); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE`+portion, databaseID, tableName, limit)
		if err != nil {
			return err
		}
		moved, err = res.RowsAffected()
		return err
	})
	return moved, err
}

func (s *Store) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting a transaction: %w", err)
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return fmt.Errorf("changing the copy of a table: %w", err)
	}
	return tx.Commit()
}
