// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type AnomalyRow struct {
	ID         string    `json:"id"`
	DatabaseID string    `json:"database_id"`
	TableName  string    `json:"table_name"`
	Kind       string    `json:"kind"`
	Observed   float64   `json:"observed"`
	Typical    float64   `json:"typical"`
	Detail     string    `json:"detail"`
	DetectedAt time.Time `json:"detected_at"`
}

type AnomalyFilter struct {
	DatabaseID string
	Kind       string
	Limit      int
	Offset     int
}

func (s *Store) InsertAnomaly(ctx context.Context, a AnomalyRow) error {
	if a.ID == "" {
		a.ID = NewID()
	}
	if a.DetectedAt.IsZero() {
		a.DetectedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO anomalies (id, database_id, table_name, kind, observed, typical, detail, detected_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.DatabaseID, a.TableName, a.Kind, a.Observed, a.Typical, a.Detail, a.DetectedAt.UTC())
	if err != nil {
		return fmt.Errorf("inserting anomaly: %w", err)
	}
	return nil
}

// LastAnomalyAt returns when a (table, kind) was last flagged; used for the
// cooldown that keeps one incident from producing a stream of alerts.
func (s *Store) LastAnomalyAt(ctx context.Context, databaseID, table, kind string) (time.Time, bool, error) {
	var t sql.NullTime
	err := s.db.QueryRowContext(ctx,
		`SELECT detected_at FROM anomalies WHERE database_id = ? AND table_name = ? AND kind = ? ORDER BY detected_at DESC LIMIT 1`,
		databaseID, table, kind).Scan(&t)
	if err == sql.ErrNoRows {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("reading last anomaly: %w", err)
	}
	return t.Time, t.Valid, nil
}

func (s *Store) ListAnomalies(ctx context.Context, f AnomalyFilter) ([]AnomalyRow, error) {
	q := `SELECT id, database_id, table_name, kind, observed, typical, detail, detected_at FROM anomalies WHERE database_id = ?`
	args := []interface{}{f.DatabaseID}
	if f.Kind != "" {
		q += " AND kind = ?"
		args = append(args, f.Kind)
	}
	q += " ORDER BY detected_at DESC, id DESC"
	if f.Limit > 0 {
		q += " LIMIT ?"
		args = append(args, f.Limit)
		if f.Offset > 0 {
			q += " OFFSET ?"
			args = append(args, f.Offset)
		}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing anomalies: %w", err)
	}
	defer rows.Close()
	out := make([]AnomalyRow, 0)
	for rows.Next() {
		var a AnomalyRow
		if err := rows.Scan(&a.ID, &a.DatabaseID, &a.TableName, &a.Kind, &a.Observed, &a.Typical, &a.Detail, &a.DetectedAt); err != nil {
			return nil, fmt.Errorf("scanning anomaly: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) CountAnomalies(ctx context.Context, f AnomalyFilter) (int64, error) {
	q := `SELECT COUNT(*) FROM anomalies WHERE database_id = ?`
	args := []interface{}{f.DatabaseID}
	if f.Kind != "" {
		q += " AND kind = ?"
		args = append(args, f.Kind)
	}
	var n int64
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting anomalies: %w", err)
	}
	return n, nil
}

type MinuteCount struct {
	At    time.Time
	Count int
}

// EventMinuteBuckets returns how many diff events a table had in each minute
// between from (inclusive) and before (exclusive). Bucketing in SQL bounds the
// result at one row per minute however many events there are.
//
// It buckets on the first 16 characters ("YYYY-MM-DD HH:MM") rather than with
// strftime: timestamps are written by Go as "2026-10-17 16:52:55.63 +0000 UTC",
// which SQLite's date functions cannot parse (they return NULL). All
// timestamps are stored in UTC, so the prefix is the UTC minute.
func (s *Store) EventMinuteBuckets(ctx context.Context, databaseID, table string, from, before time.Time) ([]MinuteCount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT substr(detected_at, 1, 16) AS minute, COUNT(*)
		FROM diff_events
		WHERE database_id = ? AND table_name = ? AND detected_at >= ? AND detected_at < ?
		GROUP BY minute ORDER BY minute`,
		databaseID, table, from.UTC(), before.UTC())
	if err != nil {
		return nil, fmt.Errorf("bucketing diff events: %w", err)
	}
	defer rows.Close()
	var out []MinuteCount
	for rows.Next() {
		var m string
		var n int
		if err := rows.Scan(&m, &n); err != nil {
			return nil, fmt.Errorf("scanning minute bucket: %w", err)
		}
		t, err := time.Parse("2006-01-02 15:04", m)
		if err != nil {
			continue // a malformed timestamp must not break detection for the rest
		}
		out = append(out, MinuteCount{At: t, Count: n})
	}
	return out, rows.Err()
}
