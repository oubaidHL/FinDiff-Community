// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"
	"time"
)

func TestDashboardDataOnRealStoredRows(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	a, _ := s.CreateMonitoredDatabase(ctx, MonitoredDatabase{Name: "alpha", EngineType: "postgres", ConnectionStringEncrypted: "x", IsActive: true, SnapshotIntervalSeconds: 900})
	b, _ := s.CreateMonitoredDatabase(ctx, MonitoredDatabase{Name: "beta", EngineType: "mysql", ConnectionStringEncrypted: "x", IsActive: true})

	ev := func(db, table, kind string, at time.Time) {
		e := DiffEvent{DatabaseID: db, TableName: table, ChangeType: kind, RowPrimaryKey: NewID(), DetectedAt: at}
		if err := s.InsertDiffEvent(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		ev(a, "loans", "UPDATE", now.Add(-time.Duration(i+1)*time.Hour)) // last 24h
	}
	ev(a, "loans", "INSERT", now.Add(-30*time.Hour)) // the 24h before
	ev(a, "docs", "DELETE", now.AddDate(0, 0, -3))   // 3 days ago
	ev(a, "docs", "INSERT", now.AddDate(0, 0, -40))  // outside every window
	ev(b, "orders", "INSERT", now.Add(-2*time.Hour))

	if err := s.InsertScanRun(ctx, ScanRun{DatabaseID: a, TableName: "loans", Strategy: "full", StartedAt: now.Add(-20 * time.Minute), FinishedAt: now.Add(-19 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertScanRun(ctx, ScanRun{DatabaseID: b, TableName: "orders", Strategy: "full", ErrorMessage: "connection refused", StartedAt: now.Add(-time.Hour), FinishedAt: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertAnomaly(ctx, AnomalyRow{DatabaseID: a, TableName: "loans", Kind: "ANOMALY_VOLUME_SPIKE", DetectedAt: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertSchemaChanges(ctx, []SchemaChangeRow{{DatabaseID: a, TableName: "loans", Kind: "COLUMN_ADDED", DetectedAt: now.Add(-48 * time.Hour)}}); err != nil {
		t.Fatal(err)
	}

	d, err := s.DashboardData(ctx, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Databases) != 2 || d.Databases[0].Name != "alpha" {
		t.Fatalf("databases %+v", d.Databases)
	}
	al, be := d.Databases[0], d.Databases[1]
	if al.Changes24h != 3 || al.ChangesPrev24h != 1 {
		t.Fatalf("alpha trend: now %d, before %d", al.Changes24h, al.ChangesPrev24h)
	}
	if len(al.Daily) != 7 || al.Daily[6].Date != "2026-10-18" || al.Daily[0].Date != "2026-10-12" {
		t.Fatalf("daily window %+v", al.Daily)
	}
	var upd, del, ins int
	for _, day := range al.Daily {
		upd, del, ins = upd+day.Update, del+day.Delete, ins+day.Insert
	}
	if upd != 3 || del != 1 || ins != 1 {
		t.Fatalf("alpha series upd=%d del=%d ins=%d (the 40-day-old event must be outside the window)", upd, del, ins)
	}
	if al.Anomalies7d != 1 || al.Schema7d != 1 {
		t.Fatalf("alpha anomalies=%d schema=%d", al.Anomalies7d, al.Schema7d)
	}
	if al.LastScanAt == nil || !al.LastScanAt.Equal(now.Add(-19*time.Minute)) || al.ScanErrors24h != 0 {
		t.Fatalf("alpha scan %v errors %d", al.LastScanAt, al.ScanErrors24h)
	}
	if be.ScanErrors24h != 1 || be.LastScanError != "connection refused" {
		t.Fatalf("beta scan errors %d %q", be.ScanErrors24h, be.LastScanError)
	}
	if len(d.TopTables) == 0 || d.TopTables[0].Table != "loans" || d.TopTables[0].Changes != 4 {
		t.Fatalf("top tables %+v", d.TopTables)
	}
	if len(d.Recent) == 0 || d.Recent[0].DatabaseName == "" {
		t.Fatalf("recent %+v", d.Recent)
	}
}

func TestDashboardPeriodIsBounded(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.CreateMonitoredDatabase(ctx, MonitoredDatabase{Name: "alpha", EngineType: "postgres", ConnectionStringEncrypted: "x"}); err != nil {
		t.Fatal(err)
	}
	for days, want := range map[int]int{1: 1, 90: 90, 0: 14, -1: 14, 91: 14, 1 << 40: 14} {
		d, err := s.DashboardData(ctx, days, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if d.Days != want || len(d.Databases[0].Daily) != want {
			t.Errorf("%d days asked: %d days, %d entries; want %d", days, d.Days, len(d.Databases[0].Daily), want)
		}
	}
}
