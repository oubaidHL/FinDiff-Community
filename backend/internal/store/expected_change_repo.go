// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type ExpectedChange struct {
	ID           string
	DatabaseID   string
	TableName    string // empty = applies to any table in this database
	Description  string
	ExpectedFrom time.Time
	ExpectedTo   time.Time
	Status       string // open, matched, expired
	CreatedBy    string
	CreatedAt    time.Time
}

func (s *Store) CreateExpectedChange(ctx context.Context, e ExpectedChange) (string, error) {
	if e.ID == "" {
		e.ID = NewID()
	}
	var tableName *string
	if e.TableName != "" {
		tableName = &e.TableName
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO expected_changes (id, database_id, table_name, description, expected_from, expected_to, status, created_by)
		VALUES (?, ?, ?, ?, ?, ?, 'open', ?)`,
		e.ID, e.DatabaseID, tableName, e.Description, e.ExpectedFrom.UTC(), e.ExpectedTo.UTC(), e.CreatedBy)
	if err != nil {
		return "", fmt.Errorf("inserting expected_change: %w", err)
	}
	return e.ID, nil
}

func (s *Store) ListExpectedChanges(ctx context.Context, databaseID string) ([]ExpectedChange, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, database_id, table_name, description, expected_from, expected_to, status, created_by, created_at
		FROM expected_changes WHERE database_id = ? ORDER BY expected_from DESC`, databaseID)
	if err != nil {
		return nil, fmt.Errorf("listing expected_changes: %w", err)
	}
	defer rows.Close()

	result := make([]ExpectedChange, 0)
	for rows.Next() {
		e, err := scanExpectedChange(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	return result, rows.Err()
}

func (s *Store) DeleteExpectedChange(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM expected_changes WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("deleting expected_change %s: %w", id, err)
	}
	return nil
}

// FindActiveExpectedChange returns the best-matching declared window for
// (databaseID, tableName) for changes found by a scan at "until", when the scan
// before it was at "since": they happened somewhere in between, so any window
// that overlaps that time matches. With a daily scan the change is often only
// seen long after its window has closed. A table-specific declaration wins over
// a database-wide one (table_name IS NULL). Matching is
// purely time-window based — it deliberately ignores status, since a window
// that already matched an earlier diff in the same run should still match
// later diffs in that same window rather than only the first one.
func (s *Store) FindActiveExpectedChange(ctx context.Context, databaseID, tableName string, since, until time.Time) (*ExpectedChange, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, database_id, table_name, description, expected_from, expected_to, status, created_by, created_at
		FROM expected_changes
		WHERE database_id = ? AND (table_name IS NULL OR table_name = ?) AND expected_from <= ? AND expected_to >= ?
		ORDER BY (table_name IS NULL) ASC, expected_to DESC
		LIMIT 1`, databaseID, tableName, until.UTC(), since.UTC())

	e, err := scanExpectedChange(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("finding active expected_change: %w", err)
	}
	return &e, nil
}

// MarkExpectedChangeMatched flips an 'open' window to 'matched' the first
// time a diff matches it. A no-op (0 rows affected) if it's already matched
// — expected, since a window usually matches many diffs over its lifetime.
func (s *Store) MarkExpectedChangeMatched(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE expected_changes SET status = 'matched' WHERE id = ? AND status = 'open'`, id)
	if err != nil {
		return fmt.Errorf("marking expected_change %s matched: %w", id, err)
	}
	return nil
}

// ExpireStaleExpectedChanges flips any window whose expected_to has passed
// with zero matches to 'expired' — itself a useful compliance signal ("we
// predicted this change and it never happened") — and returns those windows.
// It waits until every watched table the window is about has been scanned after
// the window closed: before that nobody can know.
func (s *Store) ExpireStaleExpectedChanges(ctx context.Context, now time.Time) ([]ExpectedChange, error) {
	rows, err := s.db.QueryContext(ctx, `
		UPDATE expected_changes SET status = 'expired' WHERE status = 'open' AND expected_to < ?
		AND NOT EXISTS (
			SELECT 1 FROM table_mappings m JOIN monitored_databases d ON d.id = m.database_id
			WHERE m.database_id = expected_changes.database_id AND m.is_monitored = 1 AND d.is_active = 1
			  AND (expected_changes.table_name IS NULL OR m.raw_table_name = expected_changes.table_name)
			  AND NOT EXISTS (
				SELECT 1 FROM scan_runs r
				WHERE r.database_id = m.database_id AND r.table_name = m.raw_table_name
				  AND r.error_message IS NULL AND r.started_at >= expected_changes.expected_to))
		RETURNING id, database_id, table_name, description, expected_from, expected_to, status, created_by, created_at`, now)
	if err != nil {
		return nil, fmt.Errorf("expiring stale expected_changes: %w", err)
	}
	defer rows.Close()
	var out []ExpectedChange
	for rows.Next() {
		e, err := scanExpectedChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func scanExpectedChange(row interface {
	Scan(dest ...interface{}) error
}) (ExpectedChange, error) {
	var e ExpectedChange
	var tableName, createdBy sql.NullString
	if err := row.Scan(&e.ID, &e.DatabaseID, &tableName, &e.Description, &e.ExpectedFrom, &e.ExpectedTo, &e.Status, &createdBy, &e.CreatedAt); err != nil {
		return ExpectedChange{}, err
	}
	e.TableName = tableName.String
	e.CreatedBy = createdBy.String
	return e, nil
}
