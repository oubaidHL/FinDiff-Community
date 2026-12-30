// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// StatsWatch is the state of the watch over the optimizer statistics of one database.
type StatsWatch struct {
	DatabaseID   string
	SettingsJSON string
	CheckedAt    *time.Time
	ReadAt       *time.Time
	LastError    string
	ReportJSON   string
}

type StatsFinding struct {
	DatabaseID  string     `json:"-"`
	Key         string     `json:"key"`
	Kind        string     `json:"kind"`
	Subject     string     `json:"subject"`
	Table       string     `json:"table"`
	Seen        string     `json:"seen"`
	Expected    string     `json:"expected"`
	FirstSeenAt time.Time  `json:"first_seen_at"`
	AlertAfter  time.Time  `json:"alert_after"`
	AlertedAt   *time.Time `json:"alerted_at"`

	Parts  map[string]StatsPart `json:"-"` // by kind and name of the part of the table
	Hidden []string             `json:"-"` // what could not be read when the problem was last seen
}

// StatsPart is the problem of one part of a table: a partition, an index, or the table itself.
type StatsPart struct {
	Since    time.Time  `json:"since"`
	Analyzed *time.Time `json:"analyzed,omitempty"` // the gathering that the problem is about
	Alerted  bool       `json:"alerted,omitempty"`
}

type StatsSilence struct {
	ID         string    `json:"id"`
	DatabaseID string    `json:"-"`
	Kind       string    `json:"kind"`
	Subject    string    `json:"subject"`
	Key        string    `json:"key"` // of one single problem; Kind and Subject do not count then
	Until      time.Time `json:"until"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
}

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

// GetStatsWatch returns an empty watch for a database that has none yet.
func (s *Store) GetStatsWatch(ctx context.Context, databaseID string) (StatsWatch, error) {
	w := StatsWatch{DatabaseID: databaseID}
	var checked, read sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT settings_json, checked_at, read_at, last_error, report_json FROM stats_watch WHERE database_id = ?`, databaseID).
		Scan(&w.SettingsJSON, &checked, &read, &w.LastError, &w.ReportJSON)
	if err == sql.ErrNoRows {
		return w, nil
	}
	if err != nil {
		return w, fmt.Errorf("reading the statistics watch: %w", err)
	}
	w.CheckedAt, w.ReadAt = timePtr(checked), timePtr(read)
	return w, nil
}

func (s *Store) SaveStatsSettings(ctx context.Context, databaseID, settingsJSON string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO stats_watch (database_id, settings_json) VALUES (?, ?)
		ON CONFLICT(database_id) DO UPDATE SET settings_json = excluded.settings_json`, databaseID, settingsJSON)
	if err != nil {
		return fmt.Errorf("saving the statistics settings: %w", err)
	}
	return nil
}

// SaveStatsFailure notes a check that did not work. The older reading stays.
func (s *Store) SaveStatsFailure(ctx context.Context, databaseID, message string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO stats_watch (database_id, checked_at, last_error) VALUES (?, ?, ?)
		ON CONFLICT(database_id) DO UPDATE SET checked_at = excluded.checked_at, last_error = excluded.last_error`, databaseID, at.UTC(), message)
	if err != nil {
		return fmt.Errorf("saving the statistics check: %w", err)
	}
	return nil
}

func (s *Store) SaveStatsReport(ctx context.Context, databaseID, reportJSON string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO stats_watch (database_id, checked_at, read_at, last_error, report_json) VALUES (?1, ?2, ?2, '', ?3)
		ON CONFLICT(database_id) DO UPDATE SET checked_at = excluded.checked_at, read_at = excluded.read_at, last_error = '', report_json = excluded.report_json`, databaseID, at.UTC(), reportJSON)
	if err != nil {
		return fmt.Errorf("saving the statistics check: %w", err)
	}
	return nil
}

func (s *Store) ListStatsFindings(ctx context.Context, databaseID string) ([]StatsFinding, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT finding_key, kind, subject, table_name, seen, expected, first_seen_at, alert_after, alerted_at, parts_json, hidden_json
		FROM stats_findings WHERE database_id = ? ORDER BY first_seen_at DESC, kind, subject`, databaseID)
	if err != nil {
		return nil, fmt.Errorf("listing the statistics findings: %w", err)
	}
	defer rows.Close()
	out := make([]StatsFinding, 0)
	for rows.Next() {
		f := StatsFinding{DatabaseID: databaseID}
		var alerted sql.NullTime
		var parts, hidden string
		if err := rows.Scan(&f.Key, &f.Kind, &f.Subject, &f.Table, &f.Seen, &f.Expected, &f.FirstSeenAt, &f.AlertAfter, &alerted, &parts, &hidden); err != nil {
			return nil, fmt.Errorf("listing the statistics findings: %w", err)
		}
		if err := errors.Join(json.Unmarshal([]byte(parts), &f.Parts), json.Unmarshal([]byte(hidden), &f.Hidden)); err != nil {
			return nil, fmt.Errorf("listing the statistics findings: %w", err)
		}
		f.AlertedAt = timePtr(alerted)
		out = append(out, f)
	}
	return out, rows.Err()
}

// ReplaceStatsFindings makes findings the open ones of a database.
func (s *Store) ReplaceStatsFindings(ctx context.Context, databaseID string, findings []StatsFinding) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("saving the statistics findings: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM stats_findings WHERE database_id = ?`, databaseID); err != nil {
		return fmt.Errorf("saving the statistics findings: %w", err)
	}
	for _, f := range findings {
		var alerted interface{}
		if f.AlertedAt != nil {
			alerted = f.AlertedAt.UTC()
		}
		parts, err := json.Marshal(f.Parts)
		if err != nil {
			return fmt.Errorf("saving the statistics findings: %w", err)
		}
		hidden, err := json.Marshal(f.Hidden)
		if err != nil {
			return fmt.Errorf("saving the statistics findings: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO stats_findings (database_id, finding_key, kind, subject, table_name, seen, expected, first_seen_at, alert_after, alerted_at, parts_json, hidden_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, databaseID, f.Key, f.Kind, f.Subject, f.Table, f.Seen, f.Expected, f.FirstSeenAt.UTC(), f.AlertAfter.UTC(), alerted, string(parts), string(hidden)); err != nil {
			return fmt.Errorf("saving the statistics findings: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) CreateStatsSilence(ctx context.Context, x StatsSilence) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx, `INSERT INTO stats_silences (id, database_id, kind, subject, finding_key, until, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, x.DatabaseID, x.Kind, x.Subject, x.Key, x.Until.UTC(), x.CreatedBy, time.Now().UTC())
	if err != nil {
		return "", fmt.Errorf("saving the snooze: %w", err)
	}
	return id, nil
}

// ListStatsSilences returns the ones that are still in force.
func (s *Store) ListStatsSilences(ctx context.Context, databaseID string, now time.Time) ([]StatsSilence, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, subject, finding_key, until, created_by, created_at FROM stats_silences WHERE database_id = ? AND until > ? ORDER BY until`, databaseID, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("listing the snoozes: %w", err)
	}
	defer rows.Close()
	out := make([]StatsSilence, 0)
	for rows.Next() {
		x := StatsSilence{DatabaseID: databaseID}
		if err := rows.Scan(&x.ID, &x.Kind, &x.Subject, &x.Key, &x.Until, &x.CreatedBy, &x.CreatedAt); err != nil {
			return nil, fmt.Errorf("listing the snoozes: %w", err)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) DeleteStatsSilence(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM stats_silences WHERE id = ?`, id)
	return err
}
