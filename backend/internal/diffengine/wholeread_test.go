// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// skipping is a database that leaves rows out of its pages without any error, or has another fault.
type skipping struct {
	*memTable
	skip    func(id int64) bool
	circles bool
	noPages bool
	onCount func(n int) // called before a count
	readErr error       // of the read with one query
	counts  int
	whole   int // how often the table was read with one query
}

func (s *skipping) FetchTableRowsPage(ctx context.Context, table string, cols []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	if s.noPages && after != nil {
		return nil, fmt.Errorf("a strange type: %w", common.ErrKeyNotPageable)
	}
	if s.circles {
		after = nil
	}
	all := *s.memTable
	all.rows = nil
	for _, r := range s.rows {
		if s.skip == nil || !s.skip(r["id"].(int64)) {
			all.rows = append(all.rows, r)
		}
	}
	page, err := all.FetchTableRowsPage(ctx, table, cols, after, limit)
	s.page = all.page
	return page, err
}

func (s *skipping) CountRows(context.Context, string) (int64, error) {
	s.counts++
	if s.onCount != nil {
		s.onCount(s.counts)
	}
	return int64(len(s.rows)), nil
}

func (s *skipping) EachRow(_ context.Context, _ string, portion int, handle func([]map[string]interface{}) error) error {
	s.whole++
	for i := 0; i < len(s.rows); i += portion {
		if err := handle(append([]map[string]interface{}(nil), s.rows[i:min(i+portion, len(s.rows))]...)); err != nil {
			return err
		}
		if s.readErr != nil {
			return s.readErr
		}
	}
	return nil
}

// smallPages keeps the tables of these tests small.
func smallPages(t *testing.T) {
	old := scanPageSize
	scanPageSize = 500
	t.Cleanup(func() { scanPageSize = old })
}

func TestRowsThatThePagesSkipAreNotReportedAsDeleted(t *testing.T) {
	smallPages(t)
	f := newScanFixture(t)
	f.monitor("mem")
	m := &skipping{memTable: &memTable{engine: "mssql", keyed: true, rows: numberedRows(1200, "1")}}
	f.scanMemThrough(m, m.memTable)
	if m.whole != 0 {
		t.Fatal("a table that was read well was read twice")
	}

	m.rows = numberedRows(1199, "1") // one is really deleted
	m.rows[699]["v"] = "2"           // and one that the pages skip has changed
	m.skip = func(id int64) bool { return id > 500 && id <= 800 }
	if r := f.scanMemThrough(m, m.memTable); r.Error != nil || r.RowCount != 1199 {
		t.Fatalf("%+v", r)
	}
	f.wantCounts(0, 1, 1)
	got := f.messages("ROWS_SKIPPED_BY_PAGES")
	if len(got) != 1 || got[0].Severity != "WARN" || !strings.Contains(got[0].Message, "gave only 899 of its 1199 rows") || !strings.Contains(got[0].Message, "other 300") {
		t.Fatalf("messages: %+v", got)
	}
}

func TestNothingIsDeletedWhenTheSkippedRowsCannotBeRead(t *testing.T) {
	smallPages(t)
	f := newScanFixture(t)
	f.monitor("mem")
	m := &skipping{memTable: &memTable{engine: "mssql", keyed: true, rows: numberedRows(1200, "1")}}
	f.scanMemThrough(m, m.memTable)

	m.rows = numberedRows(1199, "1")
	m.skip = func(id int64) bool { return id > 500 && id <= 800 }
	m.readErr = errors.New("connection reset by peer")
	r := f.scanMemThrough(m, m.memTable)
	if r.Error == nil || !strings.Contains(r.Error.Error(), "899 of the 1199 rows") {
		t.Fatalf("error: %v", r.Error)
	}
	f.wantCounts(0, 0, 0)
	if n, _ := f.st.CountRowStates(f.ctx, f.db, "mem"); n != 1200 {
		t.Fatalf("the copy has %d rows, want all 1200", n)
	}
	if got := f.messages("SNAPSHOT_FAILED"); len(got) != 1 || !strings.Contains(got[0].Message, "mem: 899 of the 1199 rows") {
		t.Fatalf("messages: %+v", got)
	}

	m.readErr = nil
	f.scanMemThrough(m, m.memTable)
	f.wantCounts(0, 0, 1)
}

func TestAFirstCopyIsCompleteAlthoughThePagesSkipRows(t *testing.T) {
	smallPages(t)
	for name, m := range map[string]*skipping{
		"skipped": {skip: func(id int64) bool { return id%3 == 0 }},
		"circles": {circles: true},
		"no page": {noPages: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newScanFixture(t)
			f.monitor("mem")
			m.memTable = &memTable{engine: "mssql", keyed: true, rows: numberedRows(1200, "1")}
			if r := f.scanMemThrough(m, m.memTable); r.Error != nil || r.RowCount != 1200 {
				t.Fatalf("%+v", r)
			}
			if n, _ := f.st.CountRowStates(f.ctx, f.db, "mem"); n != 1200 {
				t.Fatalf("the copy has %d rows", n)
			}
			want := 1
			if m.noPages {
				want = 0 // this is a known kind of key and no fault
			}
			if got := f.messages("ROWS_SKIPPED_BY_PAGES"); len(got) != want {
				t.Fatalf("messages: %+v, want %d", got, want)
			}
			m.rows = numberedRows(1190, "1")
			f.scanMemThrough(m, m.memTable)
			f.wantCounts(0, 0, 10)
		})
	}
}

// Rows come and go while the table is read. That is neither a fault nor a reason to lose a change.
func TestATableThatIsWrittenToGivesNoFalseAlarm(t *testing.T) {
	smallPages(t)
	for name, during := range map[string]func(m *skipping){
		// Behind the page being read, so this scan does not meet them.
		"added": func(m *skipping) {
			for id := int64(-50); id < 0; id++ {
				m.rows = append(m.rows, map[string]interface{}{"id": id, "v": "1"})
			}
		},
		"deleted": func(m *skipping) { m.rows = m.rows[:1150] },
		"both": func(m *skipping) {
			m.rows = append(m.rows[:1150:1150], map[string]interface{}{"id": int64(-1), "v": "1"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newScanFixture(t)
			f.monitor("mem")
			m := &skipping{memTable: &memTable{engine: "mssql", keyed: true, rows: numberedRows(1200, "1")}}
			f.scanMemThrough(m, m.memTable)
			m.onPage = func(page int) {
				if page == 2 {
					m.onPage = nil
					during(m)
				}
			}
			if r := f.scanMemThrough(m, m.memTable); r.Error != nil {
				t.Fatal(r.Error)
			}
			m.page = 0
			f.scanMemThrough(m, m.memTable)
			ins, del := map[string]int{"added": 50, "both": 1}[name], map[string]int{"deleted": 50, "both": 50}[name]
			f.wantCounts(ins, 0, del)
			if got := f.messages("ROWS_SKIPPED_BY_PAGES"); len(got) != 0 {
				t.Fatalf("a false alarm: %+v", got)
			}
		})
	}
}

// 1.1.1 left the rest of a day out when a page ended in the middle of it, but no whole day.
func TestRowsOfADayThat111LeftOutAreNotNew(t *testing.T) {
	smallPages(t)
	for _, typ := range []string{"DATE", "DATETIME"} {
		t.Run(typ, func(t *testing.T) {
			f := newScanFixture(t)
			at := ""
			if typ == "DATETIME" {
				at = " 00:00:00"
			}
			f.exec(`CREATE TABLE sales (day ` + typ + `, id INTEGER, v TEXT, PRIMARY KEY (day, id))`)
			f.exec(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < 2399) INSERT INTO sales SELECT date('2024-01-01', '+' || (i/300) || ' days') || '` + at + `', i, '1' FROM n`)
			f.monitor("sales")
			f.scan()
			if _, err := f.st.DB().Exec(`DELETE FROM current_row_state WHERE row_key LIKE 'pk:2024-01-02%' AND CAST(substr(row_key, instr(row_key, char(31)) + 1) AS INTEGER) >= 500`); err != nil {
				t.Fatal(err)
			}
			f.madeBy111()
			f.exec(`INSERT INTO sales VALUES ('2024-02-01` + at + `', 1, '1'), ('2023-01-01` + at + `', 1, '1')`) // new days
			f.exec(`UPDATE sales SET v = '2' WHERE id = 7`)
			f.exec(`DELETE FROM sales WHERE id = 8`)
			f.scan()
			f.wantCounts(2, 1, 1)
			if got := f.messages("TABLE_COPY_COMPLETED"); len(got) != 1 || !strings.Contains(got[0].Message, " 100 row(s)") {
				t.Fatalf("messages: %+v", got)
			}
			f.exec(`INSERT INTO sales VALUES ('2024-01-02` + at + `', 99999, '1')`)
			f.scan()
			f.wantCounts(3, 1, 1)
		})
	}
}

// With some keys every scan of 1.1.1 failed after its first page, so there is a part of a copy but
// no finished snapshot to compare with.
func TestATableThat111NeverReadToItsEndIsAnnounced(t *testing.T) {
	smallPages(t)
	f := newScanFixture(t)
	f.monitor("mem")
	m := &memTable{engine: "mssql", keyType: "decimal", keyed: true, rows: numberedRows(1200, "1"), failPage: 2}
	if r := f.scanMem(m); r.Error == nil {
		t.Fatal("the scan should have failed")
	}
	f.madeBy111()
	m.failPage = 0
	f.scanMemOK(m)
	f.wantCounts(0, 0, 0)
	if got := f.messages("TABLE_COPY_COMPLETED"); len(got) != 1 || !strings.Contains(got[0].Message, "never read this table to its end") {
		t.Fatalf("messages: %+v", got)
	}
	m.rows = numberedRows(1201, "1")
	f.scanMemOK(m)
	f.wantCounts(1, 0, 0)
	if got := f.messages("TABLE_COPY_COMPLETED"); len(got) != 1 {
		t.Fatalf("messages: %+v", got)
	}
}
