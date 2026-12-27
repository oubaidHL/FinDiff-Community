// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

type ReportSchedule struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	DatabaseID string     `json:"database_id"`
	Frequency  string     `json:"frequency"`
	Weekday    int        `json:"weekday"`
	DayOfMonth int        `json:"day_of_month"`
	HourUTC    int        `json:"hour_utc"`
	Recipients []string   `json:"recipients"`
	Enabled    bool       `json:"enabled"`
	NextRunAt  time.Time  `json:"next_run_at"`
	LastRunAt  *time.Time `json:"last_run_at"`
	LastStatus string     `json:"last_status"`
	LastError  string     `json:"last_error"`
	LastPeriod string     `json:"last_period"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
}

const reportScheduleCols = `id, name, database_id, frequency, weekday, day_of_month, hour_utc, recipients_json, enabled, next_run_at, last_run_at, last_status, last_error, last_period, created_by, created_at`

func scanReportSchedule(row rowScanner) (*ReportSchedule, error) {
	var r ReportSchedule
	var enabled int
	var rec string
	var last sql.NullTime
	if err := row.Scan(&r.ID, &r.Name, &r.DatabaseID, &r.Frequency, &r.Weekday, &r.DayOfMonth, &r.HourUTC, &rec, &enabled, &r.NextRunAt, &last, &r.LastStatus, &r.LastError, &r.LastPeriod, &r.CreatedBy, &r.CreatedAt); err != nil {
		return nil, err
	}
	r.Enabled = enabled != 0
	if err := json.Unmarshal([]byte(rec), &r.Recipients); err != nil || r.Recipients == nil {
		r.Recipients = []string{}
	}
	if last.Valid {
		t := last.Time
		r.LastRunAt = &t
	}
	return &r, nil
}

func (s *Store) CreateReportSchedule(ctx context.Context, r ReportSchedule) (string, error) {
	id := NewID()
	rec, _ := json.Marshal(r.Recipients)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO report_schedules (id, name, database_id, frequency, weekday, day_of_month, hour_utc, recipients_json, enabled, next_run_at, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, r.Name, r.DatabaseID, r.Frequency, r.Weekday, r.DayOfMonth, r.HourUTC, string(rec), boolToInt(r.Enabled), r.NextRunAt.UTC(), r.CreatedBy, time.Now().UTC())
	if err != nil {
		return "", fmt.Errorf("creating report schedule: %w", err)
	}
	return id, nil
}

func (s *Store) GetReportSchedule(ctx context.Context, id string) (*ReportSchedule, error) {
	r, err := scanReportSchedule(s.db.QueryRowContext(ctx, `SELECT `+reportScheduleCols+` FROM report_schedules WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return r, err
}

func (s *Store) ListReportSchedules(ctx context.Context) ([]ReportSchedule, error) {
	return s.queryReportSchedules(ctx, `SELECT `+reportScheduleCols+` FROM report_schedules ORDER BY created_at`)
}

func (s *Store) ListDueReportSchedules(ctx context.Context, now time.Time) ([]ReportSchedule, error) {
	return s.queryReportSchedules(ctx, `SELECT `+reportScheduleCols+` FROM report_schedules WHERE enabled = 1 AND next_run_at <= ? ORDER BY next_run_at`, now.UTC())
}

func (s *Store) queryReportSchedules(ctx context.Context, q string, args ...any) ([]ReportSchedule, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ReportSchedule, 0)
	for rows.Next() {
		r, err := scanReportSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// UpdateReportSchedule edits the configuration and its recomputed next run.
func (s *Store) UpdateReportSchedule(ctx context.Context, r ReportSchedule) error {
	rec, _ := json.Marshal(r.Recipients)
	_, err := s.db.ExecContext(ctx,
		`UPDATE report_schedules SET name = ?, frequency = ?, weekday = ?, day_of_month = ?, hour_utc = ?, recipients_json = ?, enabled = ?, next_run_at = ? WHERE id = ?`,
		r.Name, r.Frequency, r.Weekday, r.DayOfMonth, r.HourUTC, string(rec), boolToInt(r.Enabled), r.NextRunAt.UTC(), r.ID)
	return err
}

func (s *Store) RecordReportRun(ctx context.Context, id, status, errMsg, period string, next *time.Time) error {
	q := `UPDATE report_schedules SET last_run_at = ?, last_status = ?, last_error = ?, last_period = ?`
	args := []any{time.Now().UTC(), status, errMsg, period}
	if next != nil {
		q += `, next_run_at = ?`
		args = append(args, next.UTC())
	}
	q += ` WHERE id = ?`
	args = append(args, id)
	_, err := s.db.ExecContext(ctx, q, args...)
	return err
}

func (s *Store) DeleteReportSchedule(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM report_schedules WHERE id = ?`, id)
	return err
}
