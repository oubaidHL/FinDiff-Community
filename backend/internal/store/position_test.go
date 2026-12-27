// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"
)

// The position in a ROWVERSION column of SQL Server is eight bytes, not text.
func TestAScanPositionKeepsEveryByte(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := s.CreateMonitoredDatabase(ctx, MonitoredDatabase{Name: "x", EngineType: "mssql", ConnectionStringEncrypted: "x"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.UpsertTableMapping(ctx, TableMapping{DatabaseID: db, RawTableName: "dbo.t", IsMonitored: true})
	if err != nil {
		t.Fatal(err)
	}
	const position = "\x00\x00\x00\x00\x00\xff\xfe\x00"
	if err := s.UpdateIncrementalScanState(ctx, TableMapping{ID: id, ScanStrategy: "full"}, position, 1); err != nil {
		t.Fatal(err)
	}
	m, err := s.ListTableMappings(ctx, db)
	if err != nil || len(m) != 1 || m[0].IncrementalCursor != position {
		t.Fatalf("%q came back as %q (%v)", position, m[0].IncrementalCursor, err)
	}
}
