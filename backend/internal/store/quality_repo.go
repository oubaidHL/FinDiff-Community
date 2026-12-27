// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

type QualityRule struct {
	ID         string     `json:"id"`
	DatabaseID string     `json:"database_id"`
	Name       string     `json:"name"`
	Table      string     `json:"table"`
	Kind       string     `json:"kind"`
	Columns    []string   `json:"columns"`
	Min        *float64   `json:"min"`
	Max        *float64   `json:"max"`
	Enabled    bool       `json:"enabled"`
	LastStatus string     `json:"last_status"`
	LastCount  int64      `json:"last_count"`
	LastError  string     `json:"last_error"`
	LastRunAt  *time.Time `json:"last_run_at"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
}

const qualityCols = `id, database_id, name, table_name, kind, columns_json, min_value, max_value, enabled, last_status, last_count, last_error, last_run_at, created_by, created_at`

func scanQualityRule(row rowScanner) (*QualityRule, error) {
	var r QualityRule
	var cols string
	var enabled int
	var mn, mx sql.NullFloat64
	var last sql.NullTime
	if err := row.Scan(&r.ID, &r.DatabaseID, &r.Name, &r.Table, &r.Kind, &cols, &mn, &mx, &enabled, &r.LastStatus, &r.LastCount, &r.LastError, &last, &r.CreatedBy, &r.CreatedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(cols), &r.Columns)
	if r.Columns == nil {
		r.Columns = []string{}
	}
	if mn.Valid {
		v := mn.Float64
		r.Min = &v
	}
	if mx.Valid {
		v := mx.Float64
		r.Max = &v
	}
	r.Enabled = enabled != 0
	if last.Valid {
		t := last.Time
		r.LastRunAt = &t
	}
	return &r, nil
}

func (s *Store) CreateQualityRule(ctx context.Context, r QualityRule) (string, error) {
	id := NewID()
	cols, _ := json.Marshal(r.Columns)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO quality_rules (id, database_id, name, table_name, kind, columns_json, min_value, max_value, enabled, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, r.DatabaseID, r.Name, r.Table, r.Kind, string(cols), r.Min, r.Max, boolToInt(r.Enabled), r.CreatedBy, time.Now().UTC())
	if err != nil {
		return "", fmt.Errorf("creating quality rule: %w", err)
	}
	return id, nil
}

func (s *Store) GetQualityRule(ctx context.Context, id string) (*QualityRule, error) {
	r, err := scanQualityRule(s.db.QueryRowContext(ctx, `SELECT `+qualityCols+` FROM quality_rules WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return r, err
}

func (s *Store) ListQualityRules(ctx context.Context, databaseID string) ([]QualityRule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+qualityCols+` FROM quality_rules WHERE database_id = ? ORDER BY table_name, created_at`, databaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]QualityRule, 0)
	for rows.Next() {
		r, err := scanQualityRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *Store) SetQualityRuleEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE quality_rules SET enabled = ? WHERE id = ?`, boolToInt(enabled), id)
	return err
}

func (s *Store) RecordQualityResult(ctx context.Context, id, status string, count int64, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE quality_rules SET last_status = ?, last_count = ?, last_error = ?, last_run_at = ? WHERE id = ?`, status, count, errMsg, time.Now().UTC(), id)
	return err
}

func (s *Store) DeleteQualityRule(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM quality_rules WHERE id = ?`, id)
	return err
}
