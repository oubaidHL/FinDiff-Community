// SPDX-License-Identifier: AGPL-3.0-only

//go:build !windows

package retention

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestExportsAreReadableByTheirOwnerOnly(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	db, err := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "d", EngineType: "sqlite", ConnectionStringEncrypted: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertDiffEvent(ctx, &store.DiffEvent{ID: store.NewID(), DatabaseID: db, TableName: "t", ChangeType: "INSERT", DetectedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "exports")
	file, err := ExportBeforePrune(ctx, st, time.Now(), dir)
	if err != nil || file == "" {
		t.Fatalf("%q %v", file, err)
	}
	for p, want := range map[string]os.FileMode{dir: 0o700, file: 0o600} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %o", p, fi.Mode(), err, want)
		}
	}
}
