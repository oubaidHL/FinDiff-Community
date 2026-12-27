// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ScanRun is one table's outcome from one snapshot job execution — the raw
// material for a per-table "scan footprint" report.
type ScanRun struct {
	ID           string
	DatabaseID   string
	TableName    string
	Strategy     string
	RowsScanned  int64
	DiffCount    int
	DurationMs   int64
	ErrorMessage string
	StartedAt    time.Time
	FinishedAt   time.Time
}

func (s *Store) InsertScanRun(ctx context.Context, r ScanRun) error {
	if r.ID == "" {
		r.ID = NewID()
	}
	var errMsg *string
	if r.ErrorMessage != "" {
		errMsg = &r.ErrorMessage
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO scan_runs (id, database_id, table_name, strategy, rows_scanned, diff_count, duration_ms, error_message, started_at, finished_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.DatabaseID, r.TableName, r.Strategy, r.RowsScanned, r.DiffCount, r.DurationMs, errMsg, r.StartedAt, r.FinishedAt)
	if err != nil {
		return fmt.Errorf("inserting scan_run: %w", err)
	}
	return nil
}

// LastScanStartedAt is when a database was last scanned, or the zero time.
func (s *Store) LastScanStartedAt(ctx context.Context, databaseID string) (time.Time, error) {
	var t time.Time
	err := s.db.QueryRowContext(ctx, `SELECT started_at FROM scan_runs WHERE database_id = ? ORDER BY started_at DESC LIMIT 1`, databaseID).Scan(&t)
	if err == sql.ErrNoRows {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("reading the last scan time: %w", err)
	}
	return t, nil
}

// TableScanFootprint aggregates a table's scan_runs within a window — run
// count, throughput, and the most recent run's outcome.
type TableScanFootprint struct {
	TableName        string
	Strategy         string // from the most recent run
	RunCount         int
	AvgDurationMs    int64
	LastDurationMs   int64
	TotalRowsScanned int64
	LastRunAt        time.Time
	LastError        string
}

// ScanFootprint aggregates scan_runs for databaseID since the given cutoff,
// one entry per table. Aggregation happens in Go rather than SQL (no window
// functions) since a "greatest-n-per-group" last-run lookup alongside a
// GROUP BY average is awkward in portable SQL, and the row volume here
// (retention-bounded, one row per table per snapshot run) is small enough
// that this is simpler and just as correct.
func (s *Store) ScanFootprint(ctx context.Context, databaseID string, since time.Time) ([]TableScanFootprint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT table_name, strategy, rows_scanned, diff_count, duration_ms, error_message, finished_at
		FROM scan_runs WHERE database_id = ? AND finished_at >= ?
		ORDER BY table_name, finished_at ASC`, databaseID, since)
	if err != nil {
		return nil, fmt.Errorf("querying scan_runs: %w", err)
	}
	defer rows.Close()

	byTable := map[string]*TableScanFootprint{}
	var order []string
	for rows.Next() {
		var tableName, strategy string
		var rowsScanned int64
		var diffCount int
		var durationMs int64
		var errMsg sql.NullString
		var finishedAt time.Time
		if err := rows.Scan(&tableName, &strategy, &rowsScanned, &diffCount, &durationMs, &errMsg, &finishedAt); err != nil {
			return nil, fmt.Errorf("scanning scan_run: %w", err)
		}

		f, ok := byTable[tableName]
		if !ok {
			f = &TableScanFootprint{TableName: tableName}
			byTable[tableName] = f
			order = append(order, tableName)
		}
		f.RunCount++
		f.TotalRowsScanned += rowsScanned
		f.AvgDurationMs += (durationMs - f.AvgDurationMs) / int64(f.RunCount) // running average
		// Rows are ordered oldest-to-newest per table, so the last iteration
		// for a table always holds its most recent run.
		f.Strategy = strategy
		f.LastDurationMs = durationMs
		f.LastRunAt = finishedAt
		f.LastError = errMsg.String
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	result := make([]TableScanFootprint, 0, len(order))
	for _, t := range order {
		result = append(result, *byTable[t])
	}
	return result, nil
}

// LastScanTimes returns when each table of a database was last scanned to the end. A failed scan does not
// count, so that such a table is tried again at the next tick and not after its whole interval.
func (s *Store) LastScanTimes(ctx context.Context, databaseID string) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT table_name, started_at FROM scan_runs r
		WHERE database_id = ? AND error_message IS NULL AND started_at = (
			SELECT MAX(started_at) FROM scan_runs WHERE database_id = r.database_id AND table_name = r.table_name AND error_message IS NULL)`, databaseID)
	if err != nil {
		return nil, fmt.Errorf("querying last scans: %w", err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var table string
		var at time.Time
		if err := rows.Scan(&table, &at); err != nil {
			return nil, fmt.Errorf("scanning last scan: %w", err)
		}
		out[table] = at
	}
	return out, rows.Err()
}

// DeleteScanRunsBefore prunes scan_runs older than cutoff — called from the
// same retention pass that prunes diff_events, so this history doesn't grow
// without bound either. The last good scan of each table stays: the scheduler counts from it.
func (s *Store) DeleteScanRunsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM scan_runs WHERE finished_at < ? AND (error_message IS NOT NULL OR EXISTS (
			SELECT 1 FROM scan_runs newer
			WHERE newer.database_id = scan_runs.database_id AND newer.table_name = scan_runs.table_name
			  AND newer.error_message IS NULL AND newer.started_at > scan_runs.started_at))`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("pruning scan_runs: %w", err)
	}
	return res.RowsAffected()
}
