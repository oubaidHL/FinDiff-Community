// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
)

func TestAFailedFullScanDoesNotMoveThePosition(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("trades")
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "watermark", "id", 1, nil, false); err != nil {
		t.Fatal(err)
	}
	n := scanPageSize + 10
	f.scanPaged(f.ctx, &pagedAdapter{rows: pagedRows(n, "1")}, id) // baseline
	f.scanPaged(f.ctx, &pagedAdapter{rows: pagedRows(n, "1")}, id) // partial: the next is a full pass
	before, _ := f.st.GetTableMapping(f.ctx, id)
	if r := f.scanPaged(f.ctx, &pagedAdapter{rows: pagedRows(n+5, "1"), failPage: 2}, id); r.Error == nil {
		t.Fatal("the scan should have failed")
	}
	after, _ := f.st.GetTableMapping(f.ctx, id)
	if after.IncrementalCursor != before.IncrementalCursor || after.RunsSinceReconcile != before.RunsSinceReconcile {
		t.Fatalf("a failed full scan moved the position from %q (%d) to %q (%d)", before.IncrementalCursor, before.RunsSinceReconcile, after.IncrementalCursor, after.RunsSinceReconcile)
	}
}

// Somebody chooses another scan column while a scan is running: its position is not saved for the
// new column.
func TestSettingsChangedDuringAScanKeepTheirOwnPosition(t *testing.T) {
	f := newSource(t, `create table t(id integer primary key, u integer, v integer); insert into t values (1, 1, 60000), (2, 2, 62000)`)
	m := f.mapTable(f.db, "t")
	if err := f.st.UpdateTableScanSettings(f.ctx, m, "watermark", "v", 20, nil, false); err != nil {
		t.Fatal(err)
	}
	f.scan()
	cfg, _ := f.st.GetMonitoredDatabase(f.ctx, f.db)
	started, _ := f.st.GetTableMapping(f.ctx, m)
	if started.IncrementalCursor != "62000" {
		t.Fatalf("position %q", started.IncrementalCursor)
	}
	// The scan below began with column v; meanwhile the setting became column u.
	if err := f.st.UpdateTableScanSettings(f.ctx, m, "watermark", "u", 20, nil, false); err != nil {
		t.Fatal(err)
	}
	a := &pagedAdapter{rows: []map[string]interface{}{{"id": int64(1), "u": int64(1), "v": int64(60000)}}}
	meta := map[string]adapters.TableMetadata{"t": {TableName: "t", Columns: []adapters.ColumnMetadata{{ColumnName: "id", IsPrimaryKey: true}, {ColumnName: "u"}, {ColumnName: "v"}}}}
	started.IncrementalCursor = ""
	if r := f.svc.snapshotTable(f.ctx, a, cfg, *started, meta); r.Error != nil {
		t.Fatal(r.Error)
	}
	if now, _ := f.st.GetTableMapping(f.ctx, m); now.IncrementalCursor != "" || now.RunsSinceReconcile != 20 {
		t.Fatalf("position %q and %d runs were saved for the other column", now.IncrementalCursor, now.RunsSinceReconcile)
	}
	f.exec(`insert into t values (3, 3, 1); update t set u = 4, v = 2 where id = 1`)
	if r := f.scan(); r.DiffCount != 2 {
		t.Fatalf("%d changes, want 2", r.DiffCount)
	}
}

func TestAnEmptyValueInTheScanColumnIsNoPosition(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("trades")
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "watermark", "id", 20, nil, false); err != nil {
		t.Fatal(err)
	}
	m, _ := f.st.GetTableMapping(f.ctx, id)
	m.WatermarkColumn = "changed"
	cfg, _ := f.st.GetMonitoredDatabase(f.ctx, f.db)
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "watermark", "changed", 20, nil, false); err != nil {
		t.Fatal(err)
	}
	// PostgreSQL and Oracle sort empty values last.
	a := &pagedAdapter{rows: []map[string]interface{}{{"id": int64(1), "changed": int64(5)}, {"id": int64(2), "changed": nil}}}
	if r := f.svc.snapshotTableWatermark(f.ctx, a, cfg, *m, []string{"id"}, &store.Snapshot{ID: "x"}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if m, _ = f.st.GetTableMapping(f.ctx, id); m.IncrementalCursor != "5" {
		t.Fatalf("position %q, want 5", m.IncrementalCursor)
	}
}

func TestATableThatReturnsToItsOldContentIsLookedAt(t *testing.T) {
	for name, breakOff := range map[string]bool{"after a scan that broke off": true, "after a change during the scan": false} {
		t.Run(name, func(t *testing.T) {
			f := newScanFixture(t)
			id := f.monitor("payments")
			n := scanPageSize + 10
			original, changed := pagedRows(n, "10"), pagedRows(n, "10")
			changed[0]["amount"] = "99"
			a := &undoneAdapter{checksum: original}
			scan := func(rows []map[string]interface{}, checksum []map[string]interface{}, failPage int) error {
				a.pagedAdapter = pagedAdapter{rows: rows, failPage: failPage}
				a.checksum, a.asked = checksum, 0
				dbCfg, _ := f.st.GetMonitoredDatabase(f.ctx, f.db)
				m, _ := f.st.GetTableMapping(f.ctx, id)
				meta := map[string]adapters.TableMetadata{"payments": {TableName: "payments", Columns: []adapters.ColumnMetadata{{ColumnName: "id", IsPrimaryKey: true}, {ColumnName: "amount"}}}}
				return f.svc.snapshotTable(f.ctx, a, dbCfg, *m, meta).Error
			}
			if err := scan(original, original, 0); err != nil {
				t.Fatal(err)
			}
			if breakOff {
				if scan(changed, changed, 2) == nil {
					t.Fatal("the scan should have failed")
				}
			} else {
				// The checksum was taken just before the row changed; a small extra row makes it a new one.
				first := append(pagedRows(n, "10"), map[string]interface{}{"id": int64(n + 1), "amount": "1"})
				second := append(pagedRows(n, "10"), map[string]interface{}{"id": int64(n + 1), "amount": "1"})
				second[0]["amount"] = "99"
				if err := scan(second, first, 0); err != nil {
					t.Fatal(err)
				}
				original = first
			}
			f.wantCounts(map[bool]int{true: 0, false: 1}[breakOff], 1, 0)
			if err := scan(original, original, 0); err != nil { // and back to 10
				t.Fatal(err)
			}
			f.wantCounts(map[bool]int{true: 0, false: 1}[breakOff], 2, 0)
		})
	}
}

// undoneAdapter gives the first checksum for another content than the rows it serves.
type undoneAdapter struct {
	pagedAdapter
	checksum []map[string]interface{}
	always   bool // for the second time as well
	asked    int
}

func (a *undoneAdapter) TableChecksum(context.Context, string, []string) (int64, string, error) {
	a.asked++
	rows := a.rows
	if a.asked == 1 || a.always {
		rows = a.checksum
	}
	return int64(len(rows)), common.TableHash(rows) + fmt.Sprint(len(rows)), nil
}

// The table can look the same before and after the rows are read and still have been different in
// between. The checksum then stands for rows that were never stored, and may not hide them for good.
func TestAChecksumOfRowsThatWereNotReadHidesNothingForGood(t *testing.T) {
	const n = 5
	with := func(amount string) []map[string]interface{} {
		rows := pagedRows(n, "10")
		rows[0]["amount"] = amount
		return rows
	}
	for name, c := range map[string]struct {
		read, checksum []map[string]interface{}
		always         bool
		scans          int
		want           [3]int // inserts, updates, deletes in the end
	}{
		"a row was there only while the table was read": {append(with("77"), pagedRows(n+1, "10")[n]), with("77"), true, 1, [3]int{1, 1, 1}},
		"a value was there only while it was read":      {with("99"), with("77"), true, 21, [3]int{0, 2, 0}},
		"a change was undone before the row was read":   {with("10"), with("77"), false, 1, [3]int{0, 1, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newScanFixture(t)
			id := f.monitor("payments")
			a := &undoneAdapter{}
			scan := func(rows, checksum []map[string]interface{}, always bool) {
				t.Helper()
				a.pagedAdapter = pagedAdapter{rows: rows}
				a.checksum, a.always, a.asked = checksum, always, 0
				dbCfg, _ := f.st.GetMonitoredDatabase(f.ctx, f.db)
				m, _ := f.st.GetTableMapping(f.ctx, id)
				meta := map[string]adapters.TableMetadata{"payments": {TableName: "payments", Columns: []adapters.ColumnMetadata{{ColumnName: "id", IsPrimaryKey: true}, {ColumnName: "amount"}}}}
				if err := f.svc.snapshotTable(f.ctx, a, dbCfg, *m, meta).Error; err != nil {
					t.Fatal(err)
				}
			}
			scan(pagedRows(n, "10"), pagedRows(n, "10"), false)
			scan(c.read, c.checksum, c.always)
			for i := 0; i < c.scans; i++ { // the table is quiet now, with the content of the checksum
				scan(c.checksum, c.checksum, false)
			}
			f.wantCounts(c.want[0], c.want[1], c.want[2])
		})
	}
}

// With a daily scan a change is often seen only after its window has closed. It is still the
// expected one.
func TestAChangeFoundAfterItsWindowIsStillExpected(t *testing.T) {
	f := newSource(t, ratesSchema)
	f.mapTable(f.db, "rates")
	f.scan()
	now := time.Now().UTC()
	if _, err := f.st.DB().Exec(`UPDATE scan_runs SET started_at = ?, finished_at = ?`, now.Add(-24*time.Hour), now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	window := func(from, to time.Duration) {
		if _, err := f.st.CreateExpectedChange(f.ctx, store.ExpectedChange{DatabaseID: f.db, TableName: "rates", Description: "yearly", ExpectedFrom: now.Add(from), ExpectedTo: now.Add(to)}); err != nil {
			t.Fatal(err)
		}
	}
	window(-40*time.Hour, -30*time.Hour) // already covered by the scan before
	f.exec(`update rates set rate = 3 where id = 1`)
	if f.scan(); f.latest().Expected {
		t.Fatal("a window that closed before the last scan was taken")
	}
	if _, err := f.st.DB().Exec(`UPDATE scan_runs SET started_at = ?`, now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	window(-5*time.Hour, -4*time.Hour)
	f.exec(`update rates set rate = 4 where id = 1`)
	if f.scan(); !f.latest().Expected {
		t.Fatal("the change was found after its window and is shown as unexpected")
	}
}

func TestAFailedScanIsTriedAgainBeforeItsWholeInterval(t *testing.T) {
	f := newSource(t, ratesSchema)
	m := f.mapTable(f.db, "rates")
	day := 86400
	if err := f.st.UpdateTableScanSettings(f.ctx, m, "full", "", 20, &day, false); err != nil {
		t.Fatal(err)
	}
	f.exec(`alter table rates rename to away`)
	due := func(want int) {
		t.Helper()
		if res, err := f.svc.SnapshotDatabaseIfIdle(f.ctx, f.db); err != nil || len(res) != want {
			t.Fatalf("%d tables scanned, want %d (%v)", len(res), want, err)
		}
	}
	due(1) // fails
	due(1) // so it is due again
	f.exec(`alter table away rename to rates`)
	due(1)
	due(0) // now it has a day
	// Cleaning up old scan records must not make the scheduler forget the last good scan.
	if _, err := f.st.DeleteScanRunsBefore(f.ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	due(0)
}
