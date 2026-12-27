// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
)

// BackupTo writes a consistent, defragmented copy of the whole local store to
// path using SQLite's VACUUM INTO. It is safe to run while the app is serving:
// it reads a single transaction snapshot, so the copy never contains a
// half-applied write. The destination must not already exist.
//
// The store uses a single connection (to avoid SQLITE_BUSY with WAL), so other
// queries wait while the copy runs; for a store this size that is brief.
//
// The copy contains password hashes and *encrypted* monitored-database
// connection strings. It is useless without the same FINDIFF_MASTER_KEY, but
// the file must still be treated as sensitive.
func (s *Store) BackupTo(ctx context.Context, path string) error {
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("backing up local store: %w", err)
	}

	// Verify the copy itself, not the live DB: a backup nobody can open is
	// worse than no backup because it looks like protection.
	cp, err := sql.Open("sqlite", path)
	if err != nil {
		return fmt.Errorf("opening backup for verification: %w", err)
	}
	defer cp.Close()
	var result string
	if err := cp.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return fmt.Errorf("verifying backup: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("backup failed integrity check: %s", result)
	}
	return nil
}
