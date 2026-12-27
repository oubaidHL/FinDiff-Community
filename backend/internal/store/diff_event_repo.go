// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type DiffEvent struct {
	ID               string
	DatabaseID       string
	TableName        string
	CategoryPosition string
	ChangeType       string // INSERT, UPDATE, DELETE
	RowPrimaryKey    string
	OldValuesJSON    string
	NewValuesJSON    string
	DetectedAt       time.Time
	Expected         bool
	ExpectedChangeID string // empty when this diff matched no declared expected_changes window

	// Review workflow (zero values mean "never touched" = open).
	ReviewStatus   string
	Assignee       string
	TicketRef      string
	AcknowledgedBy string
	CommentCount   int
}

// InsertDiffEvent takes e by pointer so a generated ID/DetectedAt is visible
// to the caller afterwards — needed so the WebSocket broadcast can carry the
// same complete event a GET /diff-events call would later return, not a
// half-populated one.
func (s *Store) InsertDiffEvent(ctx context.Context, e *DiffEvent) error {
	return insertDiffEvent(ctx, s.db, e)
}

// execer is *sql.DB or *sql.Tx.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertDiffEvent(ctx context.Context, db execer, e *DiffEvent) error {
	if e.ID == "" {
		e.ID = NewID()
	}
	if e.DetectedAt.IsZero() {
		e.DetectedAt = time.Now().UTC()
	}
	var expectedChangeID *string
	if e.ExpectedChangeID != "" {
		expectedChangeID = &e.ExpectedChangeID
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO diff_events (id, database_id, table_name, category_position, change_type, row_primary_key, old_values_json, new_values_json, detected_at, expected, expected_change_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.DatabaseID, e.TableName, e.CategoryPosition, e.ChangeType, e.RowPrimaryKey, e.OldValuesJSON, e.NewValuesJSON, e.DetectedAt, boolToInt(e.Expected), expectedChangeID)
	if err != nil {
		return fmt.Errorf("inserting diff_event: %w", err)
	}
	return nil
}

type DiffEventFilter struct {
	DatabaseID string
	ChangeType string
	TableName  string
	RowKey     string // with TableName: the history of exactly one row
	From       *time.Time
	To         *time.Time
	Expected   *bool
	Review     string // "open" or "acknowledged"; empty = any
	Assignee   string // exact username; empty = any
	Limit      int
	Offset     int
}

// buildDiffEventWhere is shared by ListDiffEvents and CountDiffEvents so
// their filtering can never drift apart from each other — a mismatch there
// would make "page X of Y" lie about how many rows actually match.
func buildDiffEventWhere(f DiffEventFilter) (string, []interface{}) {
	clause := " WHERE 1=1"
	var args []interface{}

	if f.DatabaseID != "" {
		clause += " AND database_id = ?"
		args = append(args, f.DatabaseID)
	}
	if f.ChangeType != "" {
		clause += " AND change_type = ?"
		args = append(args, f.ChangeType)
	}
	if f.RowKey != "" {
		clause += " AND table_name = ? AND row_primary_key = ?"
		args = append(args, f.TableName, f.RowKey)
	} else if f.TableName != "" {
		clause += " AND table_name LIKE ?"
		args = append(args, "%"+f.TableName+"%")
	}
	if f.From != nil {
		clause += " AND detected_at >= ?"
		args = append(args, f.From.UTC()) // stored times are UTC text
	}
	if f.To != nil {
		clause += " AND detected_at <= ?"
		args = append(args, f.To.UTC())
	}
	if f.Expected != nil {
		clause += " AND expected = ?"
		args = append(args, boolToInt(*f.Expected))
	}
	switch f.Review {
	case ReviewOpen:
		clause += " AND COALESCE(r.status, 'open') = 'open'"
	case ReviewAcknowledged:
		clause += " AND r.status = 'acknowledged'"
	}
	if f.Assignee != "" {
		clause += " AND r.assignee = ?"
		args = append(args, f.Assignee)
	}
	return clause, args
}

// selectReviewedEvents reads changes together with their review; scan them with scanReviewedEvents.
const selectReviewedEvents = `SELECT e.id, e.database_id, e.table_name, e.category_position, e.change_type, e.row_primary_key, e.old_values_json, e.new_values_json, e.detected_at, e.expected, e.expected_change_id,
		COALESCE(r.status, 'open'), COALESCE(r.assignee, ''), COALESCE(r.ticket_ref, ''), COALESCE(r.acknowledged_by, ''),
		(SELECT COUNT(*) FROM event_comments c WHERE c.event_id = e.id)
		FROM diff_events e LEFT JOIN event_reviews r ON r.event_id = e.id`

func (s *Store) ListDiffEvents(ctx context.Context, f DiffEventFilter) ([]DiffEvent, error) {
	where, args := buildDiffEventWhere(f)
	query := selectReviewedEvents + where + ` ORDER BY e.detected_at DESC, e.id DESC`
	if f.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, f.Limit)
		if f.Offset > 0 {
			query += " OFFSET ?"
			args = append(args, f.Offset)
		}
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing diff_events: %w", err)
	}
	defer rows.Close()
	return scanReviewedEvents(rows)
}

func scanReviewedEvents(rows *sql.Rows) ([]DiffEvent, error) {
	// A nil slice would marshal to JSON `null` instead of `[]`, which crashes
	// frontend code calling .length/.map on the response — always return a
	// real (possibly empty) slice from anything exposed over the API.
	result := make([]DiffEvent, 0)
	for rows.Next() {
		var e DiffEvent
		var category, rowPK, oldJSON, newJSON, expectedChangeID sql.NullString
		var expected int
		if err := rows.Scan(&e.ID, &e.DatabaseID, &e.TableName, &category, &e.ChangeType, &rowPK, &oldJSON, &newJSON, &e.DetectedAt, &expected, &expectedChangeID,
			&e.ReviewStatus, &e.Assignee, &e.TicketRef, &e.AcknowledgedBy, &e.CommentCount); err != nil {
			return nil, fmt.Errorf("scanning diff_event: %w", err)
		}
		e.CategoryPosition, e.RowPrimaryKey = category.String, rowPK.String
		e.OldValuesJSON, e.NewValuesJSON = oldJSON.String, newJSON.String
		e.Expected, e.ExpectedChangeID = expected != 0, expectedChangeID.String
		result = append(result, e)
	}
	return result, rows.Err()
}

// CountDiffEvents mirrors ListDiffEvents' filtering (minus pagination) so
// the frontend can render "page X of Y" / total-count controls.
func (s *Store) CountDiffEvents(ctx context.Context, f DiffEventFilter) (int64, error) {
	where, args := buildDiffEventWhere(f)
	query := `SELECT COUNT(*) FROM diff_events e LEFT JOIN event_reviews r ON r.event_id = e.id` + where

	var count int64
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("counting diff_events: %w", err)
	}
	return count, nil
}

// DiffEventTableCount is how many changes of each kind one table had.
type DiffEventTableCount struct {
	TableName                 string
	Inserts, Updates, Deletes int
}

// CountDiffEventsByTable counts every event that matches the filter, per table, most changed first.
func (s *Store) CountDiffEventsByTable(ctx context.Context, f DiffEventFilter) ([]DiffEventTableCount, error) {
	where, args := buildDiffEventWhere(f)
	rows, err := s.db.QueryContext(ctx, `SELECT e.table_name, SUM(e.change_type = 'INSERT'), SUM(e.change_type = 'UPDATE'), SUM(e.change_type = 'DELETE')
		FROM diff_events e LEFT JOIN event_reviews r ON r.event_id = e.id`+where+` GROUP BY e.table_name ORDER BY COUNT(*) DESC, e.table_name`, args...)
	if err != nil {
		return nil, fmt.Errorf("counting diff_events per table: %w", err)
	}
	defer rows.Close()
	var out []DiffEventTableCount
	for rows.Next() {
		var c DiffEventTableCount
		if err := rows.Scan(&c.TableName, &c.Inserts, &c.Updates, &c.Deletes); err != nil {
			return nil, fmt.Errorf("scanning diff_events count: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListDiffEventsBefore returns every diff_event older than cutoff — used by
// the retention exporter to write out what's about to be pruned.
func (s *Store) ListDiffEventsBefore(ctx context.Context, cutoff time.Time) ([]DiffEvent, error) {
	rows, err := s.db.QueryContext(ctx, selectReviewedEvents+` WHERE e.detected_at < ?`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("listing diff_events before %s: %w", cutoff, err)
	}
	defer rows.Close()
	return scanReviewedEvents(rows)
}
