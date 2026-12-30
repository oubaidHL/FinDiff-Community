// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type MonitoredDatabase struct {
	ID                        string
	Name                      string
	EngineType                string
	ConnectionStringEncrypted string
	SnapshotIntervalSeconds   int
	IsActive                  bool
	CreatedAt                 time.Time
}

func (s *Store) CreateMonitoredDatabase(ctx context.Context, d MonitoredDatabase) (string, error) {
	if d.ID == "" {
		d.ID = NewID()
	}
	if d.SnapshotIntervalSeconds == 0 {
		d.SnapshotIntervalSeconds = 900
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO monitored_databases (id, name, engine_type, connection_string_encrypted, snapshot_interval_seconds, is_active)
		VALUES (?, ?, ?, ?, ?, ?)`,
		d.ID, d.Name, d.EngineType, d.ConnectionStringEncrypted, d.SnapshotIntervalSeconds, boolToInt(d.IsActive))
	if err != nil {
		return "", fmt.Errorf("inserting monitored database: %w", err)
	}
	return d.ID, nil
}

func (s *Store) ListMonitoredDatabases(ctx context.Context) ([]MonitoredDatabase, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, engine_type, connection_string_encrypted, snapshot_interval_seconds, is_active, created_at
		FROM monitored_databases ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("listing monitored databases: %w", err)
	}
	defer rows.Close()

	result := make([]MonitoredDatabase, 0)
	for rows.Next() {
		var d MonitoredDatabase
		var isActive int
		if err := rows.Scan(&d.ID, &d.Name, &d.EngineType, &d.ConnectionStringEncrypted, &d.SnapshotIntervalSeconds, &isActive, &d.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning monitored database: %w", err)
		}
		d.IsActive = isActive != 0
		result = append(result, d)
	}
	return result, rows.Err()
}

func (s *Store) GetMonitoredDatabase(ctx context.Context, id string) (*MonitoredDatabase, error) {
	var d MonitoredDatabase
	var isActive int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, engine_type, connection_string_encrypted, snapshot_interval_seconds, is_active, created_at
		FROM monitored_databases WHERE id = ?`, id).
		Scan(&d.ID, &d.Name, &d.EngineType, &d.ConnectionStringEncrypted, &d.SnapshotIntervalSeconds, &isActive, &d.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetching monitored database %s: %w", id, err)
	}
	d.IsActive = isActive != 0
	return &d, nil
}

// UpdateMonitoredDatabase updates a database's editable fields.
// connectionStringEncrypted is a pointer so the caller can leave the
// existing (encrypted) connection string untouched when the user is only
// renaming or adjusting the interval — matching the pattern already used
// for the AI provider's API key and the SMTP password: editing a form
// doesn't require re-entering a secret that's already stored.
func (s *Store) UpdateMonitoredDatabase(ctx context.Context, id, name string, connectionStringEncrypted *string, snapshotIntervalSeconds int, isActive bool) error {
	if connectionStringEncrypted != nil {
		_, err := s.db.ExecContext(ctx, `
			UPDATE monitored_databases
			SET name = ?, connection_string_encrypted = ?, snapshot_interval_seconds = ?, is_active = ?
			WHERE id = ?`,
			name, *connectionStringEncrypted, snapshotIntervalSeconds, boolToInt(isActive), id)
		if err != nil {
			return fmt.Errorf("updating monitored database %s: %w", id, err)
		}
		return nil
	}

	_, err := s.db.ExecContext(ctx, `
		UPDATE monitored_databases
		SET name = ?, snapshot_interval_seconds = ?, is_active = ?
		WHERE id = ?`,
		name, snapshotIntervalSeconds, boolToInt(isActive), id)
	if err != nil {
		return fmt.Errorf("updating monitored database %s: %w", id, err)
	}
	return nil
}

// DeleteMonitoredDatabase removes a database and everything FinDiff itself
// derived from monitoring it. SQLite's foreign_keys pragma is never
// enabled in this app (see Store.Open), so nothing cascades automatically
// — every dependent table is cleaned up explicitly here, in one
// transaction, so a failure partway can't leave the database gone but its
// data orphaned. app_events (the audit trail) is deliberately NOT
// cascaded — a record like "connection failed for this database" stays
// meaningful history even after the registration is removed. AI
// conversations are left alone for the same reason: a conversation that
// referenced this database is still worth keeping.
func (s *Store) DeleteMonitoredDatabase(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting database delete transaction: %w", err)
	}
	defer tx.Rollback()

	statements := []string{
		`DELETE FROM current_row_state WHERE database_id = ?`,
		// reviews/comments first, while the events they point at still exist
		`DELETE FROM event_reviews WHERE event_id IN (SELECT id FROM diff_events WHERE database_id = ?)`,
		`DELETE FROM event_comments WHERE event_id IN (SELECT id FROM diff_events WHERE database_id = ?)`,
		`DELETE FROM diff_events WHERE database_id = ?`,
		`DELETE FROM expected_changes WHERE database_id = ?`,
		`DELETE FROM scan_runs WHERE database_id = ?`,
		`DELETE FROM schema_changes WHERE database_id = ?`,
		`DELETE FROM schema_baselines WHERE database_id = ?`,
		`DELETE FROM anomalies WHERE database_id = ?`,
		// a drift check against a deleted database could only fail forever
		`DELETE FROM drift_watches WHERE database_a_id = ?1 OR database_b_id = ?1`,
		// a dump schedule against a deleted database could only fail forever; dump history is kept (it carries database_name)
		// a report for a deleted database could only fail forever
		`DELETE FROM report_schedules WHERE database_id = ?1`,
		`DELETE FROM quality_rules WHERE database_id = ?1`,
		`DELETE FROM stats_watch WHERE database_id = ?1`,
		`DELETE FROM stats_findings WHERE database_id = ?1`,
		`DELETE FROM stats_silences WHERE database_id = ?1`,
		`DELETE FROM dump_schedules WHERE database_id = ?1 OR source_database_id = ?1`,
		`DELETE FROM snapshot_rows WHERE snapshot_id IN (SELECT id FROM snapshots WHERE database_id = ?)`,
		`DELETE FROM snapshots WHERE database_id = ?`,
		`DELETE FROM column_mappings WHERE table_mapping_id IN (SELECT id FROM table_mappings WHERE database_id = ?)`,
		`DELETE FROM table_mappings WHERE database_id = ?`,
		`DELETE FROM table_groups WHERE database_id = ?`,
		`DELETE FROM monitored_databases WHERE id = ?`,
	}
	for _, stmt := range statements {
		if _, err := tx.ExecContext(ctx, stmt, id); err != nil {
			return fmt.Errorf("deleting monitored database %s: %w", id, err)
		}
	}

	return tx.Commit()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
