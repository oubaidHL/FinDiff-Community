// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupRoundTrip(t *testing.T) {
	ctx := context.Background()
	src, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	if _, err := src.CreateUser(ctx, "alice", "hash-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := src.CreateUserWithTempPassword(ctx, "bob", "hash-b", "editor"); err != nil {
		t.Fatal(err)
	}

	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := src.BackupTo(ctx, backup); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}

	// Restore = put the file where the app expects it and open normally; this
	// also proves migrations are not re-applied destructively to a restored DB.
	restoreDir := t.TempDir()
	data, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoreDir, "findiff.db"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(restoreDir)
	if err != nil {
		t.Fatalf("opening restored store: %v", err)
	}
	defer restored.Close()

	n, err := restored.CountUsers(ctx)
	if err != nil || n != 2 {
		t.Fatalf("restored users = %d, %v; want 2", n, err)
	}
	bob, err := restored.GetUserByUsername(ctx, "bob")
	if err != nil || bob == nil || bob.Role != "editor" || !bob.MustChangePassword {
		t.Fatalf("restored bob = %+v, %v", bob, err)
	}
}

func TestBackupRefusesToOverwrite(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	existing := filepath.Join(t.TempDir(), "precious.db")
	if err := os.WriteFile(existing, []byte("do not clobber"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.BackupTo(ctx, existing); err == nil {
		t.Fatal("BackupTo must not overwrite an existing file")
	}
	if b, _ := os.ReadFile(existing); string(b) != "do not clobber" {
		t.Fatal("existing file was modified")
	}
}
