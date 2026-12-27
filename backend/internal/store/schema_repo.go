// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type SchemaChangeRow struct {
	ID         string    `json:"id"`
	DatabaseID string    `json:"database_id"`
	TableName  string    `json:"table_name"`
	Kind       string    `json:"kind"`
	ColumnName string    `json:"column_name"`
	OldValue   string    `json:"old_value"`
	NewValue   string    `json:"new_value"`
	DetectedAt time.Time `json:"detected_at"`
}

type SchemaChangeFilter struct {
	DatabaseID string
	Kind       string
	TableName  string // substring
	From, To   *time.Time
	Limit      int
	Offset     int
}

// GetSchemaBaseline returns the last stored schema JSON for a database.
func (s *Store) GetSchemaBaseline(ctx context.Context, databaseID string) (string, bool, error) {
	var js string
	err := s.db.QueryRowContext(ctx, `SELECT schema_json FROM schema_baselines WHERE database_id = ?`, databaseID).Scan(&js)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("reading schema baseline: %w", err)
	}
	return js, true, nil
}

func (s *Store) SaveSchemaBaseline(ctx context.Context, databaseID, schemaJSON string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO schema_baselines (database_id, schema_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(database_id) DO UPDATE SET schema_json = excluded.schema_json, updated_at = excluded.updated_at`,
		databaseID, schemaJSON, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("saving schema baseline: %w", err)
	}
	return nil
}

// InsertSchemaChanges records a batch atomically: either every change from a
// scan is stored or none is, so the baseline is never advanced past changes
// that were not recorded.
func (s *Store) InsertSchemaChanges(ctx context.Context, rows []SchemaChangeRow) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting schema change batch: %w", err)
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	for _, r := range rows {
		if r.ID == "" {
			r.ID = NewID()
		}
		if r.DetectedAt.IsZero() {
			r.DetectedAt = now
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO schema_changes (id, database_id, table_name, kind, column_name, old_value, new_value, detected_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ID, r.DatabaseID, r.TableName, r.Kind, r.ColumnName, r.OldValue, r.NewValue, r.DetectedAt.UTC()); err != nil {
			return fmt.Errorf("inserting schema change: %w", err)
		}
	}
	return tx.Commit()
}

func buildSchemaWhere(f SchemaChangeFilter) (string, []interface{}) {
	clause := " WHERE database_id = ?"
	args := []interface{}{f.DatabaseID}
	if f.Kind != "" {
		clause += " AND kind = ?"
		args = append(args, f.Kind)
	}
	if f.TableName != "" {
		clause += " AND table_name LIKE ?"
		args = append(args, "%"+f.TableName+"%")
	}
	if f.From != nil {
		clause += " AND detected_at >= ?"
		args = append(args, f.From.UTC())
	}
	if f.To != nil {
		clause += " AND detected_at <= ?"
		args = append(args, f.To.UTC())
	}
	return clause, args
}

func (s *Store) ListSchemaChanges(ctx context.Context, f SchemaChangeFilter) ([]SchemaChangeRow, error) {
	where, args := buildSchemaWhere(f)
	q := `SELECT id, database_id, table_name, kind, COALESCE(column_name,''), COALESCE(old_value,''), COALESCE(new_value,''), detected_at FROM schema_changes` + where + ` ORDER BY detected_at DESC, id DESC`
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
		return nil, fmt.Errorf("listing schema_changes: %w", err)
	}
	defer rows.Close()
	out := make([]SchemaChangeRow, 0)
	for rows.Next() {
		var r SchemaChangeRow
		if err := rows.Scan(&r.ID, &r.DatabaseID, &r.TableName, &r.Kind, &r.ColumnName, &r.OldValue, &r.NewValue, &r.DetectedAt); err != nil {
			return nil, fmt.Errorf("scanning schema_change: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) CountSchemaChanges(ctx context.Context, f SchemaChangeFilter) (int64, error) {
	where, args := buildSchemaWhere(f)
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_changes`+where, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting schema_changes: %w", err)
	}
	return n, nil
}
