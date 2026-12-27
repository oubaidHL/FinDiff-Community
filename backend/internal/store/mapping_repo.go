// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

type TableMapping struct {
	ID               string
	DatabaseID       string
	RawTableName     string
	BusinessLabel    string
	CategoryPosition string
	Description      string
	IsMonitored      bool
	IsAIGenerated    bool
	GroupID          *string

	// Scale settings (see migration 0004_scale_engine.sql). ScanStrategy is
	// "full" (Tier 1 keyset-paginated scan, the default), "watermark"
	// (Tier 2: only fetch rows newer than IncrementalCursor using
	// WatermarkColumn), or an engine-native Tier 3 strategy. Incremental
	// strategies still run a full reconciliation scan every
	// FullReconcileEveryNRuns runs to catch deletes.
	ScanStrategy            string
	WatermarkColumn         string
	IncrementalCursor       string
	FullReconcileEveryNRuns int
	RunsSinceReconcile      int
	SnapshotIntervalSeconds *int
	LargeTableAck           bool

	// IgnoredColumns are the columns switched off in Schema Manager. It is not a column of
	// table_mappings: the diff engine fills it in from column_mappings before a scan.
	IgnoredColumns map[string]bool
}

type ColumnMapping struct {
	ID             string
	TableMappingID string
	RawColumnName  string
	BusinessLabel  string
	IsMonitored    bool
}

// UpsertTableMapping creates or updates the mapping for (database_id,
// raw_table_name). The id of an existing row is preserved — only the
// mutable fields are overwritten — so callers never need to look up the id
// first.
func (s *Store) UpsertTableMapping(ctx context.Context, m TableMapping) (string, error) {
	if m.ID == "" {
		m.ID = NewID()
	}

	var id string
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO table_mappings (id, database_id, raw_table_name, business_label, category_position, description, is_monitored, is_ai_generated, group_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(database_id, raw_table_name) DO UPDATE SET
			business_label = excluded.business_label,
			category_position = excluded.category_position,
			description = excluded.description,
			is_monitored = excluded.is_monitored,
			is_ai_generated = excluded.is_ai_generated,
			group_id = excluded.group_id
		RETURNING id`,
		m.ID, m.DatabaseID, m.RawTableName, m.BusinessLabel, m.CategoryPosition, m.Description, boolToInt(m.IsMonitored), boolToInt(m.IsAIGenerated), m.GroupID,
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("upserting table mapping for %s: %w", m.RawTableName, err)
	}
	return id, nil
}

func (s *Store) ListTableMappings(ctx context.Context, databaseID string) ([]TableMapping, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, database_id, raw_table_name, business_label, category_position, description, is_monitored, is_ai_generated, group_id,
		       scan_strategy, watermark_column, incremental_cursor, full_reconcile_every_n_runs, runs_since_reconcile, snapshot_interval_seconds, large_table_ack
		FROM table_mappings WHERE database_id = ? ORDER BY raw_table_name`, databaseID)
	if err != nil {
		return nil, fmt.Errorf("listing table mappings: %w", err)
	}
	defer rows.Close()

	result := make([]TableMapping, 0)
	for rows.Next() {
		m, err := scanTableMapping(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	return result, rows.Err()
}

// rowScanner covers both *sql.Rows and *sql.Row so scanTableMapping can be
// shared by list and single-row lookups.
type rowScanner interface {
	Scan(dest ...interface{}) error
}

func scanTableMapping(row rowScanner) (TableMapping, error) {
	var m TableMapping
	var isMonitored, isAI, largeTableAck int
	var groupID, watermarkColumn, incrementalCursor sql.NullString
	var snapshotIntervalSeconds sql.NullInt64
	if err := row.Scan(&m.ID, &m.DatabaseID, &m.RawTableName, &m.BusinessLabel, &m.CategoryPosition, &m.Description, &isMonitored, &isAI, &groupID,
		&m.ScanStrategy, &watermarkColumn, &incrementalCursor, &m.FullReconcileEveryNRuns, &m.RunsSinceReconcile, &snapshotIntervalSeconds, &largeTableAck); err != nil {
		return m, fmt.Errorf("scanning table mapping: %w", err)
	}
	m.IsMonitored = isMonitored != 0
	m.IsAIGenerated = isAI != 0
	m.LargeTableAck = largeTableAck != 0
	if groupID.Valid {
		m.GroupID = &groupID.String
	}
	m.WatermarkColumn = watermarkColumn.String
	m.IncrementalCursor = incrementalCursor.String
	if snapshotIntervalSeconds.Valid {
		v := int(snapshotIntervalSeconds.Int64)
		m.SnapshotIntervalSeconds = &v
	}
	return m, nil
}

// GetTableMapping returns one mapping by id, or nil when it does not exist.
func (s *Store) GetTableMapping(ctx context.Context, id string) (*TableMapping, error) {
	var databaseID string
	err := s.db.QueryRowContext(ctx, `SELECT database_id FROM table_mappings WHERE id = ?`, id).Scan(&databaseID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("finding table mapping %s: %w", id, err)
	}
	all, err := s.ListTableMappings(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i], nil
		}
	}
	return nil, nil
}

// UpdateTableScanSettings lets Schema Manager configure how a large table is
// scanned — full paginated scan (default), or watermark-column incremental
// (Tier 2) — independent of the business-label mapping fields UpsertTableMapping owns.
// The stored position belongs to one strategy and column (a value of that column, a log
// position, a version), so choosing another one starts again without it,
// with a full scan that sets a new one.
func (s *Store) UpdateTableScanSettings(ctx context.Context, tableMappingID, scanStrategy, watermarkColumn string, fullReconcileEveryNRuns int, snapshotIntervalSeconds *int, largeTableAck bool) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE table_mappings SET
			incremental_cursor = CASE WHEN scan_strategy = ?1 AND COALESCE(watermark_column, '') = ?2 THEN incremental_cursor ELSE '' END,
			runs_since_reconcile = CASE WHEN scan_strategy = ?1 AND COALESCE(watermark_column, '') = ?2 THEN runs_since_reconcile ELSE ?3 END,
			scan_strategy = ?1,
			watermark_column = ?2,
			full_reconcile_every_n_runs = ?3,
			snapshot_interval_seconds = ?4,
			large_table_ack = ?5
		WHERE id = ?6`,
		scanStrategy, watermarkColumn, fullReconcileEveryNRuns, snapshotIntervalSeconds, boolToInt(largeTableAck), tableMappingID)
	if err != nil {
		return fmt.Errorf("updating scan settings for %s: %w", tableMappingID, err)
	}
	return nil
}

// UpdateIncrementalScanState persists the progress of a Tier 2/3 incremental
// scan: the new cursor position (last watermark value / SCN / change-
// tracking version seen) and whether this run counted toward the periodic
// full-reconciliation counter. scanned is the mapping as the scan started with it: when somebody
// chose another strategy or column meanwhile, the position means nothing there and is not saved.
func (s *Store) UpdateIncrementalScanState(ctx context.Context, scanned TableMapping, incrementalCursor string, runsSinceReconcile int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE table_mappings SET incremental_cursor = ?, runs_since_reconcile = ?
		WHERE id = ? AND scan_strategy = ? AND COALESCE(watermark_column, '') = ?`,
		incrementalCursor, runsSinceReconcile, scanned.ID, scanned.ScanStrategy, scanned.WatermarkColumn)
	if err != nil {
		return fmt.Errorf("updating incremental scan state for %s: %w", scanned.ID, err)
	}
	return nil
}

// SettingUntickedNotice holds what FinDiff has to tell once after the upgrade: the columns that were
// switched off in Schema Manager before switching off had an effect. Empty means nothing (more) to
// tell.
const SettingUntickedNotice = "notice_unticked_columns"

type UntickedColumn struct {
	Database string `json:"database"`
	Table    string `json:"table"`
	Column   string `json:"column"`
}

// NoteUntickedColumns fills that notice at the first start of a version that has it.
func (s *Store) NoteUntickedColumns(ctx context.Context) error {
	if _, done, err := s.GetSetting(ctx, SettingUntickedNotice); err != nil || done {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.name, t.raw_table_name, c.raw_column_name
		FROM column_mappings c JOIN table_mappings t ON t.id = c.table_mapping_id JOIN monitored_databases d ON d.id = t.database_id
		WHERE c.is_monitored = 0 AND t.is_monitored = 1
		ORDER BY d.name, t.raw_table_name, c.raw_column_name`)
	if err != nil {
		return fmt.Errorf("listing columns that are switched off: %w", err)
	}
	defer rows.Close()
	list := []UntickedColumn{}
	for rows.Next() {
		var c UntickedColumn
		if err := rows.Scan(&c.Database, &c.Table, &c.Column); err != nil {
			return err
		}
		list = append(list, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close() // the store has one connection, and saving needs it
	value := ""
	if len(list) > 0 {
		b, err := json.Marshal(list)
		if err != nil {
			return err
		}
		value = string(b)
	}
	return s.SetSetting(ctx, SettingUntickedNotice, value)
}

// ListMonitoredTableMappings returns only the tables flagged for monitoring,
// which is what the snapshot/diff engine and scheduler act on.
func (s *Store) ListMonitoredTableMappings(ctx context.Context, databaseID string) ([]TableMapping, error) {
	all, err := s.ListTableMappings(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	monitored := make([]TableMapping, 0)
	for _, m := range all {
		if m.IsMonitored {
			monitored = append(monitored, m)
		}
	}
	return monitored, nil
}

func (s *Store) UpsertColumnMapping(ctx context.Context, m ColumnMapping) (string, error) {
	if m.ID == "" {
		m.ID = NewID()
	}

	var id string
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO column_mappings (id, table_mapping_id, raw_column_name, business_label, is_monitored)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(table_mapping_id, raw_column_name) DO UPDATE SET
			business_label = excluded.business_label,
			is_monitored = excluded.is_monitored
		RETURNING id`,
		m.ID, m.TableMappingID, m.RawColumnName, m.BusinessLabel, boolToInt(m.IsMonitored),
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("upserting column mapping for %s: %w", m.RawColumnName, err)
	}
	return id, nil
}

func (s *Store) ListColumnMappings(ctx context.Context, tableMappingID string) ([]ColumnMapping, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, table_mapping_id, raw_column_name, business_label, is_monitored
		FROM column_mappings WHERE table_mapping_id = ? ORDER BY raw_column_name`, tableMappingID)
	if err != nil {
		return nil, fmt.Errorf("listing column mappings: %w", err)
	}
	defer rows.Close()

	result := make([]ColumnMapping, 0)
	for rows.Next() {
		var m ColumnMapping
		var isMonitored int
		if err := rows.Scan(&m.ID, &m.TableMappingID, &m.RawColumnName, &m.BusinessLabel, &isMonitored); err != nil {
			return nil, fmt.Errorf("scanning column mapping: %w", err)
		}
		m.IsMonitored = isMonitored != 0
		result = append(result, m)
	}
	return result, rows.Err()
}
