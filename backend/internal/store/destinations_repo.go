// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type DumpDestination struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Kind            string     `json:"kind"`
	ConfigEncrypted string     `json:"-"`
	KeepLast        int        `json:"keep_last"`
	LastStatus      string     `json:"last_status"`
	LastError       string     `json:"last_error"`
	LastAt          *time.Time `json:"last_at"`
	CreatedBy       string     `json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
}

const destCols = `id, name, kind, config_encrypted, keep_last, last_status, last_error, last_at, created_by, created_at`

func scanDestination(row rowScanner) (*DumpDestination, error) {
	var d DumpDestination
	var last sql.NullTime
	if err := row.Scan(&d.ID, &d.Name, &d.Kind, &d.ConfigEncrypted, &d.KeepLast, &d.LastStatus, &d.LastError, &last, &d.CreatedBy, &d.CreatedAt); err != nil {
		return nil, err
	}
	if last.Valid {
		t := last.Time
		d.LastAt = &t
	}
	return &d, nil
}

func (s *Store) CreateDumpDestination(ctx context.Context, d DumpDestination) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx, `INSERT INTO dump_destinations (id, name, kind, config_encrypted, keep_last, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, d.Name, d.Kind, d.ConfigEncrypted, d.KeepLast, d.CreatedBy, time.Now().UTC())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return "", fmt.Errorf("a destination named %q already exists", d.Name)
		}
		return "", fmt.Errorf("creating destination: %w", err)
	}
	return id, nil
}

func (s *Store) GetDumpDestination(ctx context.Context, id string) (*DumpDestination, error) {
	d, err := scanDestination(s.db.QueryRowContext(ctx, `SELECT `+destCols+` FROM dump_destinations WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return d, err
}

func (s *Store) ListDumpDestinations(ctx context.Context) ([]DumpDestination, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+destCols+` FROM dump_destinations ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DumpDestination, 0)
	for rows.Next() {
		d, err := scanDestination(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDumpDestination(ctx context.Context, d DumpDestination) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dump_destinations SET name = ?, kind = ?, config_encrypted = ?, keep_last = ? WHERE id = ?`,
		d.Name, d.Kind, d.ConfigEncrypted, d.KeepLast, d.ID)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return fmt.Errorf("a destination named %q already exists", d.Name)
	}
	return err
}

// RecordDumpDestinationUse stores the outcome of the latest upload, so a broken destination shows in the list.
func (s *Store) RecordDumpDestinationUse(ctx context.Context, id, status, errMsg string) error {
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}
	_, err := s.db.ExecContext(ctx, `UPDATE dump_destinations SET last_status = ?, last_error = ?, last_at = ? WHERE id = ?`, status, errMsg, time.Now().UTC(), id)
	return err
}

func (s *Store) DeleteDumpDestination(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM dump_destinations WHERE id = ?`, id)
	return err
}
