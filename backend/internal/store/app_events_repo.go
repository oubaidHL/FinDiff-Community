// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type AppEvent struct {
	ID           string
	EventType    string
	SourceModule string
	Severity     string
	DatabaseID   *string
	Message      string
	MetadataJSON string
	CreatedAt    time.Time
}

func (s *Store) InsertAppEvent(ctx context.Context, e AppEvent) error {
	if e.ID == "" {
		e.ID = NewID()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO app_events (id, event_type, source_module, severity, database_id, message, metadata_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.EventType, e.SourceModule, e.Severity, e.DatabaseID, e.Message, e.MetadataJSON)
	if err != nil {
		return fmt.Errorf("inserting app_event: %w", err)
	}
	return nil
}

func (s *Store) ListRecentAppEvents(ctx context.Context, limit int) ([]AppEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, event_type, source_module, severity, database_id, message, metadata_json, created_at
		FROM app_events ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("listing app_events: %w", err)
	}
	defer rows.Close()

	result := make([]AppEvent, 0)
	for rows.Next() {
		e, err := scanAppEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning app_event: %w", err)
		}
		result = append(result, e)
	}
	return result, rows.Err()
}

type AppEventFilter struct {
	EventType    string
	SourceModule string
	Severity     string
	DatabaseID   string
	From         *time.Time
	To           *time.Time
	Limit        int
	Offset       int
}

func buildAppEventWhere(f AppEventFilter) (string, []interface{}) {
	clause := " WHERE 1=1"
	var args []interface{}

	if f.EventType != "" {
		clause += " AND event_type = ?"
		args = append(args, f.EventType)
	}
	if f.SourceModule != "" {
		clause += " AND source_module LIKE ?"
		args = append(args, "%"+f.SourceModule+"%")
	}
	if f.Severity != "" {
		clause += " AND severity = ?"
		args = append(args, f.Severity)
	}
	if f.DatabaseID != "" {
		clause += " AND database_id = ?"
		args = append(args, f.DatabaseID)
	}
	if f.From != nil {
		clause += " AND created_at >= ?"
		args = append(args, f.From.UTC()) // stored times are UTC text
	}
	if f.To != nil {
		clause += " AND created_at <= ?"
		args = append(args, f.To.UTC())
	}
	return clause, args
}

// ListAppEvents is the filtered/paginated counterpart to
// ListRecentAppEvents, used by System Health's UI (a real audit log view,
// not just the Dashboard's "last 5" preview ListRecentAppEvents serves).
func (s *Store) ListAppEvents(ctx context.Context, f AppEventFilter) ([]AppEvent, error) {
	where, args := buildAppEventWhere(f)
	query := `SELECT id, event_type, source_module, severity, database_id, message, metadata_json, created_at FROM app_events` + where + ` ORDER BY created_at DESC`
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
		return nil, fmt.Errorf("listing app_events: %w", err)
	}
	defer rows.Close()

	result := make([]AppEvent, 0)
	for rows.Next() {
		e, err := scanAppEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning app_event: %w", err)
		}
		result = append(result, e)
	}
	return result, rows.Err()
}

func (s *Store) CountAppEvents(ctx context.Context, f AppEventFilter) (int64, error) {
	where, args := buildAppEventWhere(f)
	query := `SELECT COUNT(*) FROM app_events` + where

	var count int64
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("counting app_events: %w", err)
	}
	return count, nil
}

func scanAppEvent(row rowScanner) (AppEvent, error) {
	var e AppEvent
	var metadataJSON sql.NullString
	if err := row.Scan(&e.ID, &e.EventType, &e.SourceModule, &e.Severity, &e.DatabaseID, &e.Message, &metadataJSON, &e.CreatedAt); err != nil {
		return AppEvent{}, err
	}
	e.MetadataJSON = metadataJSON.String
	return e, nil
}
