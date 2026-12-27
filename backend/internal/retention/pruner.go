// SPDX-License-Identifier: AGPL-3.0-only

// Package retention prunes old diff_events/snapshots so the local SQLite
// store doesn't grow without bound, per the spec's Log Retention &
// Housekeeping feature.
package retention

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

const (
	SettingsKeyRetentionDays     = "retention_days"
	SettingsKeyExportBeforePrune = "retention_export_before_prune"
	SettingsKeyExportDir         = "retention_export_dir"
	DefaultRetentionDays         = 90
)

type PruneResult struct {
	RetentionDays       int
	DiffEventsDeleted   int64
	SnapshotsDeleted    int64
	SnapshotRowsDeleted int64
	ScanRunsDeleted     int64
	ExportedFile        string
}

func RetentionDays(ctx context.Context, s *store.Store) (int, error) {
	raw, ok, err := s.GetSetting(ctx, SettingsKeyRetentionDays)
	if err != nil {
		return 0, err
	}
	if !ok || raw == "" {
		return DefaultRetentionDays, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days <= 0 {
		return DefaultRetentionDays, nil
	}
	return days, nil
}

// ExportEnabled is on until an admin turns it off: history is never dropped without a copy.
func ExportEnabled(ctx context.Context, s *store.Store) bool {
	v, _, _ := s.GetSetting(ctx, SettingsKeyExportBeforePrune)
	return v != "false"
}

// ExportDir is the archive folder. A relative one lives in the data folder, the one place FinDiff
// can always write to (in the container the working directory is read-only for it).
func ExportDir(ctx context.Context, s *store.Store) string {
	dir, _, _ := s.GetSetting(ctx, SettingsKeyExportDir)
	if dir == "" {
		dir = "exports"
	}
	if filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(s.DataDir(), dir)
}

// ExportDirSetting is the archive folder as people type it: relative to the data folder when it is
// inside, so that it stays right when the data folder moves.
func ExportDirSetting(s *store.Store, dir string) string {
	if dir == "" {
		return "exports"
	}
	if filepath.IsAbs(dir) {
		rel, err := filepath.Rel(s.DataDir(), dir)
		if err != nil || !filepath.IsLocal(rel) {
			return filepath.Clean(dir)
		}
		return rel
	}
	return filepath.Clean(dir)
}

// Prune deletes diff_events, and snapshots (with their snapshot_rows) older
// than the configured retention window, then reclaims disk space with
// VACUUM. If export-before-prune is enabled, the rows are written to a
// zipped CSV/JSON archive first (see exporter.go).
func Prune(ctx context.Context, s *store.Store) (PruneResult, error) {
	days, err := RetentionDays(ctx, s)
	if err != nil {
		return PruneResult{}, err
	}
	result := PruneResult{RetentionDays: days}
	cutoff := time.Now().UTC().AddDate(0, 0, -days)

	if ExportEnabled(ctx, s) {
		file, err := ExportBeforePrune(ctx, s, cutoff, ExportDir(ctx, s))
		if err != nil {
			return result, fmt.Errorf("nothing was deleted, because the archive could not be written: %w", err)
		}
		result.ExportedFile = file
	}

	db := s.DB()

	diffRes, err := db.ExecContext(ctx, `DELETE FROM diff_events WHERE detected_at < ?`, cutoff)
	if err != nil {
		return result, fmt.Errorf("pruning diff_events: %w", err)
	}
	result.DiffEventsDeleted, _ = diffRes.RowsAffected()
	if err := s.PruneOrphanEventReviews(ctx); err != nil {
		return result, err
	}

	// The newest snapshot of a table is what the next scan is compared with, so it stays
	// however old it is: without it, a database that was paused for longer than the retention
	// period would silently get a new starting point and the changes made meanwhile be lost.
	const outdated = `created_at < ? AND EXISTS (
		SELECT 1 FROM snapshots newer
		WHERE newer.database_id = snapshots.database_id AND newer.table_name = snapshots.table_name
		  AND (newer.created_at > snapshots.created_at OR (newer.created_at = snapshots.created_at AND newer.rowid > snapshots.rowid)))`
	rowsRes, err := db.ExecContext(ctx, `
		DELETE FROM snapshot_rows WHERE snapshot_id IN (SELECT id FROM snapshots WHERE `+outdated+`)`, cutoff)
	if err != nil {
		return result, fmt.Errorf("pruning snapshot_rows: %w", err)
	}
	result.SnapshotRowsDeleted, _ = rowsRes.RowsAffected()

	snapRes, err := db.ExecContext(ctx, `DELETE FROM snapshots WHERE `+outdated, cutoff)
	if err != nil {
		return result, fmt.Errorf("pruning snapshots: %w", err)
	}
	result.SnapshotsDeleted, _ = snapRes.RowsAffected()

	scanRunsDeleted, err := s.DeleteScanRunsBefore(ctx, cutoff)
	if err != nil {
		return result, fmt.Errorf("pruning scan_runs: %w", err)
	}
	result.ScanRunsDeleted = scanRunsDeleted

	if err := vacuum(db); err != nil {
		return result, fmt.Errorf("vacuuming: %w", err)
	}

	return result, nil
}

func vacuum(db *sql.DB) error {
	_, err := db.Exec(`VACUUM`)
	return err
}
