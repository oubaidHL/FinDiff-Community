// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// One scan may touch more rows than SQLite accepts parameters.
func TestRowStatesForManyKeys(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	const n = 40_000
	rows := make([]RowState, n)
	keys := make([]string, n)
	for i := range rows {
		keys[i] = fmt.Sprintf("id=%d", i)
		rows[i] = RowState{DatabaseID: "d", TableName: "t", RowKey: keys[i], RowHash: "h", RowDataJSON: "{}", LastSeenSnapshotID: "s"}
	}
	if err := s.ApplyRowChanges(ctx, "d", "t", RowChanges{Rows: rows}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRowStatesByKeys(ctx, "d", "t", append(keys, "id=missing"))
	if err != nil || len(got) != n {
		t.Fatalf("got %d rows, %v", len(got), err)
	}
}

func TestRowHistoryIsExact(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	db, err := s.CreateMonitoredDatabase(ctx, MonitoredDatabase{Name: "d", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 900})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range [][2]string{{"rates", "id=1"}, {"rates", "id=1"}, {"rates", "id=11"}, {"old_rates", "id=1"}} {
		if _, err := s.db.Exec(`INSERT INTO diff_events (id, database_id, table_name, change_type, row_primary_key, detected_at) VALUES (?, ?, ?, 'UPDATE', ?, ?)`, NewID(), db, e[0], e[1], time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.CountDiffEvents(ctx, DiffEventFilter{DatabaseID: db, TableName: "rates", RowKey: "id=1"})
	if err != nil || n != 2 {
		t.Fatalf("history has %d events, %v", n, err)
	}
}

// A database whose tables are all scanned once a week is not late after a day.
func TestTheDashboardKnowsLongIntervals(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	db, err := s.CreateMonitoredDatabase(ctx, MonitoredDatabase{Name: "d", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 900, IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	add := func(table string, seconds *int) {
		id, err := s.UpsertTableMapping(ctx, TableMapping{DatabaseID: db, RawTableName: table, IsMonitored: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.UpdateTableScanSettings(ctx, id, "full", "", 20, seconds, false); err != nil {
			t.Fatal(err)
		}
	}
	interval := func() int {
		d, err := s.DashboardData(ctx, 7, time.Now())
		if err != nil || len(d.Databases) != 1 {
			t.Fatalf("%+v, %v", d, err)
		}
		return d.Databases[0].IntervalSeconds
	}
	week, day := 7*86400, 86400
	add("a", &week)
	add("b", &day)
	if got := interval(); got != day {
		t.Fatalf("interval %d, want the shortest of the tables, %d", got, day)
	}
	add("c", nil)
	if got := interval(); got != 900 {
		t.Fatalf("interval %d, want the database's own", got)
	}
}
