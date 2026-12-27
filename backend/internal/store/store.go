// SPDX-License-Identifier: AGPL-3.0-only

// Package store is FinDiff's own local application state (SQLite): mappings,
// snapshots, diff history, settings, users, and the app_events diagnostic
// trail. It is entirely separate from the monitored databases the adapters
// connect to.
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	_ "modernc.org/sqlite"

	"github.com/networkini/findiff/backend/internal/store/migrations"
)

type Store struct {
	dataDir string
	db      *sql.DB
}

func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("creating data dir %s: %w", dataDir, err)
	}

	// Folders made by older versions, or by hand, may be open to everyone on the machine.
	// Best effort: a mounted volume can belong to another account.
	if info, err := os.Stat(dataDir); err == nil && info.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(dataDir, info.Mode()&^0o077)
	}

	// The file holds password hashes and copies of the monitored rows, so only the
	// account that runs FinDiff may read it. SQLite gives its -wal and -shm files the
	// same permissions. Best effort: some mounted volumes do not support chmod.
	dbPath := filepath.Join(dataDir, "findiff.db")
	if f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		f.Close()
	}
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		_ = os.Chmod(p, 0o600)
	}
	// 64 MB of cache instead of 2: with a small one, saving many changes in a large store reads the
	// same index pages again and again, and everything else waits for that.
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&_pragma=cache_size(-65536)")
	if err != nil {
		return nil, fmt.Errorf("opening local store at %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1) // avoid SQLITE_BUSY under WAL + concurrent scheduler/API access

	if _, err := db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		return nil, fmt.Errorf("enabling WAL mode: %w", err)
	}

	s := &Store{db: db, dataDir: dataDir}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	return s, nil
}

// DataDir is the folder this store keeps its files in.
func (s *Store) DataDir() string { return s.dataDir }

func (s *Store) DB() *sql.DB {
	return s.db
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			filename TEXT PRIMARY KEY,
			applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`); err != nil {
		return fmt.Errorf("creating schema_migrations table: %w", err)
	}

	entries, err := migrations.Files.ReadDir(".")
	if err != nil {
		return fmt.Errorf("reading embedded migrations: %w", err)
	}

	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)

	for _, name := range names {
		var already int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE filename = ?`, name).Scan(&already); err != nil {
			return fmt.Errorf("checking migration state for %s: %w", name, err)
		}
		if already > 0 {
			continue
		}

		sqlBytes, err := migrations.Files.ReadFile(name)
		if err != nil {
			return fmt.Errorf("reading migration %s: %w", name, err)
		}

		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("starting migration transaction for %s: %w", name, err)
		}
		if _, err := tx.Exec(string(sqlBytes)); err != nil {
			tx.Rollback()
			return fmt.Errorf("applying migration %s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (filename) VALUES (?)`, name); err != nil {
			tx.Rollback()
			return fmt.Errorf("recording migration %s: %w", name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("committing migration %s: %w", name, err)
		}
	}

	return nil
}
