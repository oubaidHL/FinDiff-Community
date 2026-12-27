// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// memTable is a table of any engine, kept in memory. Its key, when it has one, is a number.
type memTable struct {
	adapters.DBAdapter
	engine   string
	keyed    bool
	key      string   // "id" when empty
	columns  []string // needed only while there are no rows
	keyType  string
	checksum bool
	rows     []map[string]interface{}
	failPage int                   // 1-based; 0 = never
	onPage   func(page int)        // called before a page is read
	changes  []adapters.ChangedRow // what the change feed says
	version  int64                 // of the change feed, when it is above 7
	page     int
}

func (m *memTable) TableChecksum(context.Context, string, []string) (int64, string, error) {
	if !m.checksum {
		return 0, "", adapters.ErrChecksumNotSupported
	}
	return int64(len(m.rows)), common.TableHash(m.rows), nil
}

func (m *memTable) FetchTableRows(context.Context, string) ([]map[string]interface{}, error) {
	return m.rows, nil
}

func (m *memTable) FetchTableRowsPage(_ context.Context, _ string, cols []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	m.page++
	if m.onPage != nil {
		m.onPage(m.page)
	}
	if m.page == m.failPage {
		return nil, errors.New("connection reset by peer")
	}
	num := func(v interface{}) float64 { var f float64; fmt.Sscan(fmt.Sprint(v), &f); return f }
	rows := append([]map[string]interface{}(nil), m.rows...)
	sort.SliceStable(rows, func(i, j int) bool { return num(rows[i][cols[0]]) < num(rows[j][cols[0]]) })
	var out []map[string]interface{}
	for _, r := range rows {
		if (after == nil || num(r[cols[0]]) > num(after[cols[0]])) && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memTable) SupportsChangeTracking(context.Context, string) (bool, error) { return true, nil }
func (m *memTable) CurrentChangeVersion(context.Context) (int64, error) {
	return max(7, m.version), nil
}
func (m *memTable) FetchRowsChangedSinceVersion(context.Context, string, []string, int64) ([]adapters.ChangedRow, int64, error) {
	return m.changes, 8, nil
}

func (f *scanFixture) scanMem(m *memTable) SnapshotResult { return f.scanMemThrough(m, m) }

// scanMemThrough scans m, read through a.
func (f *scanFixture) scanMemThrough(a adapters.DBAdapter, m *memTable) SnapshotResult {
	f.t.Helper()
	m.page = 0
	dbCfg, _ := f.st.GetMonitoredDatabase(f.ctx, f.db)
	dbCfg.EngineType = m.engine
	tables, _ := f.st.ListTableMappings(f.ctx, f.db)
	meta := adapters.TableMetadata{TableName: "mem"}
	columns := m.columns
	if len(m.rows) > 0 {
		columns = slices.Sorted(maps.Keys(m.rows[0]))
	}
	if len(columns) > 0 {
		for _, c := range columns {
			meta.Columns = append(meta.Columns, adapters.ColumnMetadata{ColumnName: c, DataType: m.keyType, IsPrimaryKey: m.keyed && c == cmp.Or(m.key, "id")})
		}
	}
	return f.svc.snapshotTable(f.ctx, a, dbCfg, tables[0], map[string]adapters.TableMetadata{"mem": meta})
}

func (f *scanFixture) scanMemOK(m *memTable) SnapshotResult {
	f.t.Helper()
	r := f.scanMem(m)
	if r.Error != nil {
		f.t.Fatal(r.Error)
	}
	return r
}

// madeBy111 makes everything stored so far look like the work of version 1.1.1.
func (f *scanFixture) madeBy111() {
	f.t.Helper()
	for _, q := range []string{
		`UPDATE snapshots SET created_at = '2026-01-01 00:00:00'`,
		`UPDATE current_row_state SET updated_at = '2026-01-01 00:00:00'`,
		`UPDATE app_settings SET value = '2026-02-01 00:00:00' WHERE key = 'exact_since'`,
	} {
		if _, err := f.st.DB().Exec(q); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (m *memTable) RoundedColumns(context.Context, string) ([]string, error) {
	return []string{"f"}, nil
}

// roundedBy111 is a row as 1.1.1 stored it. Column g has a fixed number of decimals.
func roundedBy111(row map[string]interface{}) map[string]interface{} {
	r := &rounding{asked: true, names: []string{"f"}}
	out, _ := r.form(row)
	return out
}

func floatRow(id int64, f float32, raw string) map[string]interface{} {
	return map[string]interface{}{"id": id, "f": f, "g": float32(1234567), "raw": []byte(raw)}
}

func TestFloatsRoundedBy111AreTakenOverButNoChangeIsLost(t *testing.T) {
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
			// 1.1.1 kept rows 1 to 3 rounded and rows 4 and 5 exactly.
			stored := []map[string]interface{}{
				roundedBy111(floatRow(1, 1234567, "a")), roundedBy111(floatRow(2, 0.1234567, "b")), roundedBy111(floatRow(3, 1234567, "\xff\x01")),
				floatRow(4, 1234567, "d"), floatRow(5, 7654321, "e"),
			}
			m.rows = stored
			f.scanMemOK(m)
			f.madeBy111()

			m.rows = []map[string]interface{}{
				floatRow(1, 1234567, "a"),         // only the rounding
				floatRow(2, 0.1234567, "changed"), // a change next to it
				floatRow(3, 1234567, "\xfe\x01"),  // a change of bytes that are no text
				floatRow(4, 1234568, "d"),         // a change that rounding would hide
				floatRow(5, 7654321, "e"),
			}
			for _, r := range m.rows {
				m.changes = append(m.changes, adapters.ChangedRow{PrimaryKey: r, Data: r})
			}
			if r := f.scanMemOK(m); r.RowCount != 5 {
				t.Fatalf("read %d rows", r.RowCount)
			}
			if m.keyed {
				f.wantCounts(0, 3, 0)
			} else {
				f.wantCounts(3, 0, 3)
			}

			// From now on the copy is exact, so a change from the rounded value to the exact one, which
			// would have been taken over before, is a change.
			for i, v := range []float32{1234570, 1234567} {
				m.rows = append([]map[string]interface{}{floatRow(1, v, "a")}, m.rows[1:]...)
				m.changes = []adapters.ChangedRow{{PrimaryKey: m.rows[0], Data: m.rows[0]}}
				if strategy == "watermark" {
					f.setPosition(id, "", 0) // read it again
				}
				f.scanMemOK(m)
				if m.keyed {
					f.wantCounts(0, 4+i, 0)
				} else {
					f.wantCounts(4+i, 0, 4+i)
				}
			}
		})
	}
}

// The new version may start in the very second in which 1.1.1 stored its last rows.
func TestAnUpgradeInTheSecondOfTheLastScan(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	m := &memTable{engine: "mysql", keyed: true, rows: []map[string]interface{}{roundedBy111(floatRow(1, 1234567, "a"))}}
	f.scanMemOK(m)
	f.madeBy111()
	if _, err := f.st.DB().Exec(`UPDATE app_settings SET value = '2026-01-01 00:00:00' WHERE key = 'exact_since'`); err != nil {
		t.Fatal(err)
	}
	m.rows = []map[string]interface{}{floatRow(1, 1234567, "a")}
	f.scanMemOK(m)
	f.wantCounts(0, 0, 0)
}

// A new installation has nothing from 1.1.1, not even in its first second.
func TestNothingIsOldInANewInstallation(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	m := &memTable{engine: "mysql", keyed: true, rows: []map[string]interface{}{floatRow(1, 1234570, "a")}}
	f.scanMemOK(m)
	if _, err := f.st.DB().Exec(`UPDATE current_row_state SET updated_at = (SELECT MIN(applied_at) FROM schema_migrations)`); err != nil {
		t.Fatal(err)
	}
	m.rows = []map[string]interface{}{floatRow(1, 1234567, "a")}
	f.scanMemOK(m)
	f.wantCounts(0, 1, 0)
}

func TestATableThatWasEmptyAndLosesItsKeyKeepsItsRows(t *testing.T) {
	for _, strategy := range []string{"watermark", "mssql_change_tracking"} {
		f := newScanFixture(t)
		id := f.monitor("mem")
		if err := f.st.UpdateTableScanSettings(f.ctx, id, strategy, "id", 100, nil, false); err != nil {
			t.Fatal(err)
		}
		m := &memTable{engine: "mssql", keyed: true, columns: []string{"id", "v"}}
		f.scanMemOK(m) // empty
		m.rows = numberedRows(5, "1")
		for _, r := range m.rows {
			m.changes = append(m.changes, adapters.ChangedRow{PrimaryKey: r, Data: r})
		}
		f.scanMemOK(m)
		f.wantCounts(5, 0, 0)
		m.changes = nil
		f.scanMemOK(m) // nothing new
		m.keyed = false
		f.scanMemOK(m)
		f.wantCounts(5, 0, 0)
	}
}

func TestRoundedFloatsAndANewColumnAreNotAChange(t *testing.T) {
	for _, keyed := range []bool{true, false} {
		f := newScanFixture(t)
		f.monitor("mem")
		m := &memTable{engine: "mysql", keyed: keyed}
		m.rows = []map[string]interface{}{roundedBy111(floatRow(1, 1234567, "a")), roundedBy111(floatRow(2, 7654321, "b"))}
		f.scanMemOK(m)
		f.madeBy111()
		m.rows = []map[string]interface{}{floatRow(1, 1234567, "a"), floatRow(2, 7654321, "changed")}
		for _, r := range m.rows {
			r["note"] = "n"
		}
		if r := f.scanMemOK(m); r.Rebaselined != 1 {
			t.Errorf("keyed %v: %d rows re-baselined, want 1", keyed, r.Rebaselined)
		}
		if keyed {
			f.wantCounts(0, 1, 0)
		} else {
			f.wantCounts(1, 0, 1)
		}
	}
}

// 1.1.1 kept a FLOAT key rounded, so its rows cannot be found again, and several became one.
func TestATableWithARoundedKeyGetsANewCopyAfterTheUpgrade(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	n := scanPageSize + 100
	table := func(v string) []map[string]interface{} {
		rows := make([]map[string]interface{}, n)
		for i := range rows {
			rows[i] = map[string]interface{}{"f": float32(1000001 + i), "v": v}
		}
		return rows
	}
	m := &memTable{engine: "mysql", keyed: true, key: "f"}
	seen := map[interface{}]bool{}
	for _, r := range table("1") {
		if old := roundedBy111(r); old != nil {
			r = old
		}
		if !seen[r["f"]] {
			seen[r["f"]] = true
			m.rows = append(m.rows, r)
		}
	}
	f.scanMemOK(m)
	f.madeBy111()

	m.rows, m.failPage = table("1"), 2
	if r := f.scanMem(m); r.Error == nil {
		t.Fatal("the scan should have failed")
	}
	if _, err := f.st.DB().Exec(`DELETE FROM current_row_state`); err != nil { // killed right after forgetting
		t.Fatal(err)
	}
	m.failPage = 0
	f.scanMemOK(m)
	f.wantCounts(0, 0, 0)
	if got := f.messages("TABLE_COPY_RENEWED"); len(got) == 0 || got[0].Severity != "WARN" || !strings.Contains(got[0].Message, "mem") {
		t.Fatalf("messages: %+v", got)
	}
	m.rows = table("1")[1:]
	m.rows[5]["v"] = "2"
	f.scanMemOK(m)
	f.wantCounts(0, 1, 1)
}

func numberedRows(n int, v string) []map[string]interface{} {
	rows := make([]map[string]interface{}, n)
	for i := range rows {
		rows[i] = map[string]interface{}{"id": int64(i + 1), "v": v}
	}
	return rows
}

func TestAValueThatGoesBackAfterABrokenScanIsReported(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	n := scanPageSize + 10
	m := &memTable{engine: "postgres", keyed: true, checksum: true, rows: numberedRows(n, "1")}
	f.scanMemOK(m)
	if r := f.scanMemOK(m); !r.Unchanged || m.page != 0 {
		t.Fatalf("the quick check does not work: %+v, %d pages read", r, m.page)
	}
	m.rows, m.failPage = numberedRows(n, "2"), 2
	if r := f.scanMem(m); r.Error == nil {
		t.Fatal("the scan should have failed")
	}
	f.wantCounts(0, scanPageSize, 0)
	m.rows, m.failPage = numberedRows(n, "1"), 0
	f.scanMemOK(m)
	f.wantCounts(0, 2*scanPageSize, 0)
}

func TestAValueThatGoesBackWhileItIsReadIsReported(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	m := &memTable{engine: "postgres", keyed: true, checksum: true, rows: numberedRows(5, "1")}
	m.onPage = func(int) { m.rows = numberedRows(5, "2") } // changes between the checksum and the reading
	f.scanMemOK(m)
	m.onPage = nil
	m.rows = numberedRows(5, "1") // and back: the first scan's checksum fits, its copy does not
	f.scanMemOK(m)
	f.wantCounts(0, 5, 0)
}

func TestAValueThatGoesBackBetweenTwoPagesIsReported(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	n := scanPageSize + 10
	m := &memTable{engine: "postgres", keyed: true, checksum: true, rows: numberedRows(n, "1")}
	f.scanMemOK(m)
	m.rows = append(numberedRows(n-1, "1"), map[string]interface{}{"id": int64(n), "v": "2"}) // something to read for
	m.onPage = func(page int) {
		v := "1"
		if page == 1 {
			v = "2"
		}
		m.rows = append(numberedRows(n-1, v), m.rows[n-1])
	}
	f.scanMemOK(m)
	f.wantCounts(0, scanPageSize+1, 0)
	m.onPage = nil
	f.scanMemOK(m)
	f.wantCounts(0, 2*scanPageSize+1, 0)
}

func TestAValueThatGoesBackBeforeTheFeedIsReadIsReported(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("mem")
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "mssql_change_tracking", "", 100, nil, false); err != nil {
		t.Fatal(err)
	}
	m := &memTable{engine: "mssql", keyed: true, checksum: true, rows: numberedRows(5, "1")}
	f.scanMemOK(m)
	// The checksum still sees 2, the feed already 1 again.
	back := numberedRows(5, "1")[0]
	m.rows = append([]map[string]interface{}{{"id": int64(1), "v": "2"}}, m.rows[1:]...)
	m.changes = []adapters.ChangedRow{{PrimaryKey: back, Data: back}}
	f.scanMemOK(m)
	f.wantCounts(0, 0, 0)
	m.changes = []adapters.ChangedRow{{PrimaryKey: m.rows[0], Data: m.rows[0]}}
	f.scanMemOK(m)
	f.wantCounts(0, 1, 0)
}

func TestGainingAKeyIsFollowedByAFullPassWhateverTheStrategy(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("mem")
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "watermark", "id", 100, nil, false); err != nil {
		t.Fatal(err)
	}
	m := &memTable{engine: "postgres", rows: numberedRows(5, "1")}
	f.scanMemOK(m)
	f.setPosition(id, "5", 0) // nothing is newer than this
	m.keyed, m.rows = true, append(numberedRows(5, "1")[1:], map[string]interface{}{"id": int64(1), "v": "2"})
	f.scanMemOK(m)
	f.wantCounts(0, 1, 0)
}

func TestRowsThat111NeverReadAreNotNewAlsoAfterAnotherBreak(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	m := &memTable{engine: "mssql", keyType: "money", keyed: true, checksum: true, rows: numberedRows(12000, "1")}
	f.scanMemOK(m)
	if _, err := f.st.DB().Exec(`DELETE FROM current_row_state WHERE rowid > 6000`); err != nil {
		t.Fatal(err)
	}
	f.madeBy111()
	m.rows, m.failPage = numberedRows(20000, "1"), 4 // then more rows are known than 1.1.1 had counted
	if r := f.scanMem(m); r.Error == nil {
		t.Fatal("the scan should have failed")
	}
	m.failPage = 0
	f.scanMemOK(m)
	f.wantCounts(0, 0, 0)
}

func TestRowsThat111NeverReadAreNotNew(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	m := &memTable{engine: "mssql", keyType: "money", keyed: true, checksum: true, rows: numberedRows(12000, "1")}
	f.scanMemOK(m)
	// 1.1.1 stopped after 6,000 rows, and one of those is changed and one deleted since.
	if _, err := f.st.DB().Exec(`DELETE FROM current_row_state WHERE rowid > 6000`); err != nil {
		t.Fatal(err)
	}
	f.madeBy111()
	m.rows = numberedRows(12000, "1")
	m.rows[4]["v"] = "2"
	m.rows = slices.Delete(m.rows, 5, 6)

	stop := f.failEvents() // the first attempt breaks off
	if r := f.scanMem(m); r.Error == nil {
		t.Fatal("the scan should have failed")
	}
	stop()
	f.scanMemOK(m)
	f.wantCounts(0, 1, 1)
	if got := f.messages("TABLE_COPY_COMPLETED"); len(got) != 1 || got[0].Severity != "WARN" {
		t.Fatalf("messages: %+v, want one", got)
	}
	m.rows = append(m.rows, map[string]interface{}{"id": int64(20000), "v": "1"})
	f.scanMemOK(m)
	f.wantCounts(1, 1, 1)
}

// SQLite tables have no row count to compare with, and 1.1.1 read them to their end.
func TestNewRowsOfASQLiteTableWithADateKeyAreReportedAfterTheUpgrade(t *testing.T) {
	f := newScanFixture(t)
	f.exec(`CREATE TABLE rates (day DATE PRIMARY KEY, rate TEXT)`)
	f.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 12000) INSERT INTO rates SELECT date('1990-01-01', '+' || i || ' days'), '1' FROM n`)
	f.monitor("rates")
	f.scan()
	f.madeBy111()
	f.exec(`INSERT INTO rates VALUES ('1980-01-01', '1'), ('2050-01-01', '1'), ('2050-01-02', '1')`)
	f.scan()
	f.wantCounts(3, 0, 0)
	if got := f.messages("TABLE_COPY_COMPLETED"); len(got) != 0 {
		t.Fatalf("a false message: %+v", got)
	}
}

func TestAnUpgradeOfACompleteCopyStillReportsNewRows(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	m := &memTable{engine: "mssql", keyed: true, checksum: true, rows: numberedRows(6000, "1")}
	f.scanMemOK(m)
	f.madeBy111()
	m.rows = numberedRows(6001, "1")
	f.scanMemOK(m)
	f.wantCounts(1, 0, 0)
}

// failEvents makes the store refuse every new event, as a full disk would, until stop is called.
func (f *scanFixture) failEvents() (stop func()) {
	f.t.Helper()
	exec := func(q string) {
		if _, err := f.st.DB().Exec(q); err != nil {
			f.t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER no_events BEFORE INSERT ON diff_events BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	return func() { exec(`DROP TRIGGER no_events`) }
}

// The main promise: a change is either in the history or still to be found, never in between.
func TestTheCopyNeverChangesWithoutTheEventThatReportsIt(t *testing.T) {
	for _, keyed := range []bool{true, false} {
		for _, change := range []string{"UPDATE", "DELETE", "INSERT", "KEY"} {
			t.Run(fmt.Sprintf("keyed %v %s", keyed, change), func(t *testing.T) {
				f := newScanFixture(t)
				f.monitor("mem")
				m := &memTable{engine: "postgres", keyed: keyed, rows: numberedRows(20, "1")}
				f.scanMemOK(m)
				ins, upd, del := 0, 0, 0
				switch change {
				case "UPDATE":
					m.rows = append(numberedRows(20, "1")[:19], map[string]interface{}{"id": int64(20), "v": "2"})
					upd = 1
				case "DELETE":
					m.rows, del = m.rows[:19], 1
				case "INSERT":
					m.rows, ins = numberedRows(21, "1"), 1
				case "KEY": // gained or lost, together with a delete
					m.keyed, m.rows, del = !keyed, m.rows[:19], 1
				}
				if !m.keyed && upd == 1 {
					ins, upd, del = 1, 0, 1
				}
				stop := f.failEvents()
				if r := f.scanMem(m); r.Error == nil {
					t.Fatal("the scan should have failed")
				}
				f.wantCounts(0, 0, 0)
				stop()
				f.scanMemOK(m)
				f.wantCounts(ins, upd, del)
				f.scanMemOK(m)
				f.wantCounts(ins, upd, del)
			})
		}
	}
}

// A table without a key, or one that gains or loses its key, is written in portions. Wherever a scan
// stops, the scans after it must report exactly the rest.
func TestPortionsThatBreakOffLoseAndInventNothing(t *testing.T) {
	defer func(old int) { copyPortion = old }(copyPortion)
	copyPortion = 100
	const n = 350
	rnd := rand.New(rand.NewSource(1))
	for _, c := range []struct{ before, after bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		for _, newColumn := range []bool{false, true} {
			t.Run(fmt.Sprintf("key %v to %v, new column %v", c.before, c.after, newColumn), func(t *testing.T) {
				f := newScanFixture(t)
				f.monitor("mem")
				m := &memTable{engine: "postgres", keyed: c.before, rows: numberedRows(n, "1")}
				f.scanMemOK(m)
				m.keyed = c.after
				var rows []map[string]interface{}
				changed, deleted := 0, 0
				for _, r := range numberedRows(n, "1") {
					switch rnd.Intn(3) {
					case 0:
						r["v"] = "2"
						changed++
					case 1:
						deleted++
						continue
					}
					if newColumn {
						r["note"] = "n"
					}
					rows = append(rows, r)
				}
				m.rows = rows
				// Every scan may store some events, then the store refuses: one more each time.
				db := f.st.DB()
				broken := 0
				if c.before && !c.after { // the first scan already breaks off while the rows move
					if _, err := db.Exec(fmt.Sprintf(`CREATE TRIGGER stuck BEFORE DELETE ON current_row_state WHEN (SELECT COUNT(*) FROM current_row_state) <= %d BEGIN SELECT RAISE(ABORT, 'disk full'); END`, copyPortion)); err != nil {
						t.Fatal(err)
					}
					if r := f.scanMem(m); r.Error == nil {
						t.Fatal("the scan should have failed")
					}
					if _, err := db.Exec(`DROP TRIGGER stuck`); err != nil {
						t.Fatal(err)
					}
				}
				for limit := 1; ; limit += copyPortion/2 + rnd.Intn(copyPortion) {
					if _, err := db.Exec(fmt.Sprintf(`CREATE TRIGGER full BEFORE INSERT ON diff_events WHEN (SELECT COUNT(*) FROM diff_events) >= %d BEGIN SELECT RAISE(ABORT, 'disk full'); END`, limit)); err != nil {
						t.Fatal(err)
					}
					r := f.scanMem(m)
					if _, err := db.Exec(`DROP TRIGGER full`); err != nil {
						t.Fatal(err)
					}
					if r.Error == nil {
						break
					}
					broken++
				}
				if broken == 0 {
					t.Fatal("no scan broke off")
				}
				f.scanMemOK(m)
				if c.after { // a changed row keeps its key
					f.wantCounts(0, changed, deleted)
				} else {
					f.wantCounts(changed, 0, changed+deleted)
				}
				var copied, known int
				if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM snapshot_rows), (SELECT COUNT(*) FROM current_row_state)`).Scan(&copied, &known); err != nil {
					t.Fatal(err)
				}
				if copied+known != len(rows) || (known > 0) != c.after {
					t.Fatalf("%d rows by content and %d by key are left for %d rows", copied, known, len(rows))
				}
			})
		}
	}
}

func TestAFirstCopyThatBreaksOffIsStartedAgain(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	defer func(old int) { copyPortion = old }(copyPortion)
	copyPortion = 100
	n := 2 * copyPortion
	m := &memTable{engine: "postgres", rows: numberedRows(n, "1")}
	if _, err := f.st.DB().Exec(fmt.Sprintf(`CREATE TRIGGER full BEFORE INSERT ON snapshot_rows WHEN (SELECT COUNT(*) FROM snapshot_rows) >= %d BEGIN SELECT RAISE(ABORT, 'disk full'); END`, copyPortion+5)); err != nil {
		t.Fatal(err)
	}
	if r := f.scanMem(m); r.Error == nil {
		t.Fatal("the scan should have failed")
	}
	if _, err := f.st.DB().Exec(`DROP TRIGGER full`); err != nil {
		t.Fatal(err)
	}
	if r := f.scanMemOK(m); !r.FirstEver {
		t.Fatal("it is still the first copy")
	}
	f.wantCounts(0, 0, 0)
	if r := f.scanMemOK(m); !r.Unchanged {
		t.Fatalf("%+v, want unchanged", r)
	}
}

// Every other page waits for a write transaction, so an unchanged table must not be written again.
func TestAnUnchangedTableWithoutAKeyIsNotWritten(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	m := &memTable{engine: "postgres", rows: numberedRows(20, "1")}
	f.scanMemOK(m)
	for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
		if _, err := f.st.DB().Exec(`CREATE TRIGGER no_` + op + ` BEFORE ` + op + ` ON snapshot_rows BEGIN SELECT RAISE(ABORT, 'written'); END`); err != nil {
			t.Fatal(err)
		}
	}
	if r := f.scanMemOK(m); !r.Unchanged {
		t.Fatalf("%+v, want unchanged", r)
	}
}
