// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type DriftWatch struct {
	ID                   string     `json:"id"`
	Name                 string     `json:"name"`
	DatabaseAID          string     `json:"database_a_id"`
	DatabaseBID          string     `json:"database_b_id"`
	IntervalMinutes      int        `json:"interval_minutes"`
	Enabled              bool       `json:"enabled"`
	LastRunAt            *time.Time `json:"last_run_at"`
	LastStatus           string     `json:"last_status"`
	LastDiffCount        int        `json:"last_diff_count"`
	LastSummaryJSON      string     `json:"last_summary_json"`
	LastError            string     `json:"last_error"`
	LastAlertedSignature string     `json:"-"`
	CreatedAt            time.Time  `json:"created_at"`
}

const driftWatchCols = `id, name, database_a_id, database_b_id, interval_minutes, enabled, last_run_at, last_status, last_diff_count, COALESCE(last_summary_json,''), COALESCE(last_error,''), last_alerted_signature, created_at`

func scanDriftWatch(row rowScanner) (*DriftWatch, error) {
	var w DriftWatch
	var enabled int
	var last sql.NullTime
	if err := row.Scan(&w.ID, &w.Name, &w.DatabaseAID, &w.DatabaseBID, &w.IntervalMinutes, &enabled, &last, &w.LastStatus, &w.LastDiffCount, &w.LastSummaryJSON, &w.LastError, &w.LastAlertedSignature, &w.CreatedAt); err != nil {
		return nil, err
	}
	w.Enabled = enabled != 0
	if last.Valid {
		t := last.Time
		w.LastRunAt = &t
	}
	return &w, nil
}

func (s *Store) CreateDriftWatch(ctx context.Context, w DriftWatch) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO drift_watches (id, name, database_a_id, database_b_id, interval_minutes, enabled, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, w.Name, w.DatabaseAID, w.DatabaseBID, w.IntervalMinutes, boolToInt(w.Enabled), time.Now().UTC())
	if err != nil {
		return "", fmt.Errorf("creating drift watch: %w", err)
	}
	return id, nil
}

// UpdateDriftWatch edits the configuration. Changing which databases are
// compared resets the run state, since old results no longer describe the new pair.
func (s *Store) UpdateDriftWatch(ctx context.Context, w DriftWatch) error {
	cur, err := s.GetDriftWatch(ctx, w.ID)
	if err != nil || cur == nil {
		return fmt.Errorf("drift watch %s not found", w.ID)
	}
	reset := cur.DatabaseAID != w.DatabaseAID || cur.DatabaseBID != w.DatabaseBID
	q := `UPDATE drift_watches SET name = ?, database_a_id = ?, database_b_id = ?, interval_minutes = ?, enabled = ?`
	if reset {
		q += `, last_run_at = NULL, last_status = 'PENDING', last_diff_count = 0, last_summary_json = NULL, last_error = NULL, last_alerted_signature = ''`
	}
	q += ` WHERE id = ?`
	_, err = s.db.ExecContext(ctx, q, w.Name, w.DatabaseAID, w.DatabaseBID, w.IntervalMinutes, boolToInt(w.Enabled), w.ID)
	if err != nil {
		return fmt.Errorf("updating drift watch: %w", err)
	}
	return nil
}

func (s *Store) DeleteDriftWatch(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM drift_watches WHERE id = ?`, id); err != nil {
		return fmt.Errorf("deleting drift watch: %w", err)
	}
	return nil
}

func (s *Store) GetDriftWatch(ctx context.Context, id string) (*DriftWatch, error) {
	w, err := scanDriftWatch(s.db.QueryRowContext(ctx, `SELECT `+driftWatchCols+` FROM drift_watches WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading drift watch: %w", err)
	}
	return w, nil
}

func (s *Store) ListDriftWatches(ctx context.Context) ([]DriftWatch, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+driftWatchCols+` FROM drift_watches ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("listing drift watches: %w", err)
	}
	defer rows.Close()
	out := make([]DriftWatch, 0)
	for rows.Next() {
		w, err := scanDriftWatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

// RecordDriftRun stores the outcome of one check.
func (s *Store) RecordDriftRun(ctx context.Context, id, status string, diffCount int, summaryJSON, errMsg, alertedSignature string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE drift_watches SET last_run_at = ?, last_status = ?, last_diff_count = ?, last_summary_json = ?, last_error = ?, last_alerted_signature = ?
		WHERE id = ?`, at.UTC(), status, diffCount, summaryJSON, errMsg, alertedSignature, id)
	if err != nil {
		return fmt.Errorf("recording drift run: %w", err)
	}
	return nil
}
