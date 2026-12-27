// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
)

// These tests protect what holds the parts of the scan together: where the next scan goes on, and
// which rows the comparisons get.

// maxTable is a memTable that can tell the newest value of its scan column.
type maxTable struct {
	*memTable
	newest func() interface{}
}

func (m *maxTable) MaxValue(context.Context, string, string) (interface{}, error) {
	return m.newest(), nil
}

func (f *scanFixture) position(mapping string) string {
	f.t.Helper()
	m, err := f.st.GetTableMapping(f.ctx, mapping)
	if err != nil {
		f.t.Fatal(err)
	}
	return m.IncrementalCursor
}

// A row that comes while the whole table is read, at a place that was read already, must be found
// by the next scan: so the position is where the table stood before the reading began.
func TestThePositionIsReadBeforeTheTable(t *testing.T) {
	for _, strategy := range []string{"watermark", "mssql_change_tracking"} {
		t.Run(strategy, func(t *testing.T) {
			f := newScanFixture(t)
			id := f.monitor("mem")
			if err := f.st.UpdateTableScanSettings(f.ctx, id, strategy, "v", 100, nil, false); err != nil {
				t.Fatal(err)
			}
			mem := &memTable{engine: "mssql", keyed: true}
			for i := range 5 {
				mem.rows = append(mem.rows, map[string]interface{}{"id": int64(i + 10), "v": int64(i + 1)})
			}
			m := &maxTable{memTable: mem, newest: func() interface{} { return mem.rows[len(mem.rows)-1]["v"] }}
			late := map[string]interface{}{"id": int64(1), "v": int64(6)}
			mem.onPage = func(int) { mem.onPage = nil; mem.version = 9 } // the row is written now ...
			first := f.scanMemThrough(m, mem)
			if first.Error != nil {
				t.Fatal(first.Error)
			}
			mem.rows = append(mem.rows, late) // ... and seen from now on
			want := "5"
			if strategy != "watermark" {
				want = "7"
			}
			if got := f.position(id); got != want {
				t.Fatalf("the next scan starts at %q, want %q", got, want)
			}
			mem.changes = []adapters.ChangedRow{{PrimaryKey: late, Data: late}}
			if r := f.scanMemThrough(m, mem); r.Error != nil {
				t.Fatal(r.Error)
			}
			f.wantCounts(1, 0, 0)
		})
	}
}

// For a column without a time zone the time on the clock is the value. As UTC, the position would be
// hours off, and rows would be skipped or read again.
func TestAPositionInTimeKeepsItsClock(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("mem")
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "watermark", "v", 100, nil, false); err != nil {
		t.Fatal(err)
	}
	at := func(hour int) time.Time {
		return time.Date(2026, 7, 1, hour, 30, 0, 0, time.FixedZone("", 2*3600))
	}
	mem := &memTable{engine: "oracle", keyed: true, rows: []map[string]interface{}{{"id": int64(1), "v": at(10)}}}
	m := &maxTable{memTable: mem, newest: func() interface{} { return at(10) }}
	for i, want := range []string{"2026-07-01T10:30:00+02:00", "2026-07-01T11:30:00+02:00"} { // whole table, changed rows
		if i == 1 {
			mem.rows = []map[string]interface{}{{"id": int64(1), "v": at(11)}}
			f.setPosition(id, "", 0) // memTable cannot compare times: it gives every row
		}
		if r := f.scanMemThrough(m, mem); r.Error != nil {
			t.Fatal(r.Error)
		}
		if got := f.position(id); got != want {
			t.Errorf("scan %d: the position is %q, want %q", i+1, got, want)
		}
	}
}

// 1.1.1 stored every column, also the ones switched off. Their changes must not come up when the
// rounded FLOAT values of 1.1.1 are taken over.
func TestRoundedFloatsNextToAColumnSwitchedOff(t *testing.T) {
	for _, strategy := range []string{"full", "watermark", "mysql_binlog", "no key"} {
		t.Run(strategy, func(t *testing.T) {
			f := newScanFixture(t)
			id := f.monitor("mem")
			m := &memTable{engine: "mysql", keyed: strategy != "no key"}
			if m.keyed && strategy != "full" {
				if err := f.st.UpdateTableScanSettings(f.ctx, id, strategy, "id", 100, nil, false); err != nil {
					t.Fatal(err)
				}
			}
			row := func(id int64, raw, secret string) map[string]interface{} {
				r := floatRow(id, 1234567, raw)
				r["secret"] = secret
				return r
			}
			m.rows = []map[string]interface{}{roundedBy111(row(1, "a", "s1")), roundedBy111(row(2, "b", "s1"))}
			f.scanMemOK(m)
			f.madeBy111()
			f.column(id, "secret", false)
			if m.keyed && strategy != "full" { // else the change of columns alone makes it read everything
				if err := f.svc.rememberColumns(f.ctx, id, []string{"id", "f", "g", "raw"}); err != nil {
					t.Fatal(err)
				}
				f.setPosition(id, "0", 0)
			}
			m.rows = []map[string]interface{}{row(1, "a", "s2"), row(2, "changed", "s2")}
			for _, r := range m.rows {
				m.changes = append(m.changes, adapters.ChangedRow{PrimaryKey: r, Data: r})
			}
			f.scanMemOK(m)
			if m.keyed {
				f.wantCounts(0, 1, 0)
			} else {
				f.wantCounts(1, 0, 1)
			}
		})
	}
}
