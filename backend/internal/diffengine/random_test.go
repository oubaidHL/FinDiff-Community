// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/store"
)

// The random test changes a table at random, keeps its own record of every row, and compares what
// FinDiff reports with that record: no change may be lost and none invented. To repeat a failure,
// set FINDIFF_TEST_SEED to the seed it prints. FINDIFF_TEST_ROUNDS makes it run longer.

var null = common.Normalize(nil)

type recordRow map[string]string // column -> value as FinDiff writes it

// sqlDialect is what differs between the engines in the statements of this test.
type sqlDialect struct {
	name       string
	qualified  string // the test table as FinDiff names it
	upper      bool   // unquoted names become upper case (Oracle)
	addColumn  string // column, type and default
	withValues bool   // a new column can have a default
}

var sqliteDialect = sqlDialect{name: "sqlite", qualified: "accounts", addColumn: "ALTER TABLE accounts ADD COLUMN %s INTEGER%s", withValues: true}

type randomTest struct {
	t       *testing.T
	f       *sourceFixture
	d       sqlDialect
	r       *rand.Rand
	mapping string
	scan    func() ([]SnapshotResult, error)

	real     map[int]recordRow // the table as it is
	columns  []string          // its columns
	off      map[string]bool   // switched off in FinDiff
	nextCol  int
	nextV    int
	log      []string
	lastSeen int64 // rowid of the last event looked at

	// what FinDiff must know after its last scan
	known     map[int]recordRow
	knownCols []string
	cursor    int // highest v it has read; 0 = from the start
	strategy  string
	every     int
	scans     int
	reported  int
	partial   int // scans that read only the changed rows
}

func randomSeed(t *testing.T, fallback int64) *rand.Rand {
	if s, err := strconv.ParseInt(os.Getenv("FINDIFF_TEST_SEED"), 10, 64); err == nil {
		fallback = s
	}
	t.Logf("FINDIFF_TEST_SEED=%d", fallback)
	return rand.New(rand.NewSource(fallback))
}

func randomRounds(fallback int) int {
	if n, err := strconv.Atoi(os.Getenv("FINDIFF_TEST_ROUNDS")); err == nil {
		return n
	}
	return fallback
}

func newRandomTest(t *testing.T, f *sourceFixture, d sqlDialect, r *rand.Rand, strategy string) *randomTest {
	rt := &randomTest{t: t, f: f, d: d, r: r, real: map[int]recordRow{}, off: map[string]bool{}, nextV: 100, every: 4, strategy: strategy}
	rt.scan = func() ([]SnapshotResult, error) { return f.svc.SnapshotDatabase(f.ctx, f.db) }
	for _, c := range []string{"id", "amount", "note", "v", "price"} {
		rt.columns = append(rt.columns, rt.col(c))
	}
	id, err := f.st.UpsertTableMapping(f.ctx, store.TableMapping{DatabaseID: f.db, RawTableName: d.qualified, IsMonitored: true})
	if err != nil {
		t.Fatal(err)
	}
	rt.mapping = id
	rt.set(strategy)
	for i := 1; i <= 12; i++ {
		rt.insert(i)
	}
	return rt
}

func (rt *randomTest) col(name string) string {
	if rt.d.upper {
		return strings.ToUpper(name)
	}
	return name
}

func (rt *randomTest) fail(format string, a ...any) {
	rt.t.Helper()
	rt.t.Fatalf("%s\nlast steps:\n%s", fmt.Sprintf(format, a...), strings.Join(rt.log[max(0, len(rt.log)-40):], "\n"))
}

func (rt *randomTest) exec(q string) {
	rt.t.Helper()
	rt.log = append(rt.log, q)
	if _, err := rt.f.src.Exec(q); err != nil {
		rt.fail("%s: %v", q, err)
	}
}

// value picks from few values, so that a row often returns to what it was before.
func (rt *randomTest) value(col string) string {
	if rt.r.Intn(8) == 0 {
		return null
	}
	if col == rt.col("note") {
		return []string{"a", "b", "é", "it s"}[rt.r.Intn(4)]
	}
	return strconv.Itoa(rt.r.Intn(3))
}

// newV is the value for the scan column: mostly newer than all others, sometimes equal to the
// newest, and sometimes empty.
func (rt *randomTest) newV() string {
	switch rt.r.Intn(10) {
	case 0:
		return null
	case 1, 2:
		return strconv.Itoa(rt.nextV)
	}
	rt.nextV++
	return strconv.Itoa(rt.nextV)
}

func (rt *randomTest) literal(col, v string) string {
	if v == null {
		return "NULL"
	}
	if col == rt.col("note") {
		return "'" + v + "'"
	}
	return v
}

func (rt *randomTest) insert(id int) {
	row := recordRow{}
	for _, c := range rt.columns {
		switch c {
		case rt.col("id"):
			row[c] = strconv.Itoa(id)
		case rt.col("v"):
			row[c] = rt.newV()
		default:
			row[c] = rt.value(c)
		}
	}
	rt.insertRow(id, row)
}

func (rt *randomTest) insertRow(id int, row recordRow) {
	var vals []string
	for _, c := range rt.columns {
		vals = append(vals, rt.literal(c, row[c]))
	}
	rt.exec(fmt.Sprintf("INSERT INTO accounts (%s) VALUES (%s)", strings.Join(rt.columns, ", "), strings.Join(vals, ", ")))
	rt.real[id] = row
}

func (rt *randomTest) deleteRow(id int) {
	rt.exec(fmt.Sprintf("DELETE FROM accounts WHERE id = %d", id))
	delete(rt.real, id)
}

func (rt *randomTest) copyOfTable() map[int]recordRow {
	out := map[int]recordRow{}
	for id, row := range rt.real {
		out[id] = maps.Clone(row)
	}
	return out
}

// restore puts the whole table back to an earlier content, as if somebody undid their work.
func (rt *randomTest) restore(to map[int]recordRow) {
	for _, id := range slices.Sorted(maps.Keys(rt.real)) {
		if !maps.Equal(rt.real[id], to[id]) {
			rt.deleteRow(id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(to)) {
		if rt.real[id] == nil {
			rt.insertRow(id, maps.Clone(to[id]))
		}
	}
}

func (rt *randomTest) randomID() (int, bool) {
	ids := slices.Sorted(maps.Keys(rt.real))
	if len(ids) == 0 {
		return 0, false
	}
	return ids[rt.r.Intn(len(ids))], true
}

// changeRow inserts, updates or deletes one row.
func (rt *randomTest) changeRow() {
	id, any := rt.randomID()
	switch n := rt.r.Intn(10); {
	case n < 2 || !any:
		id = 1 + rt.r.Intn(30)
		if rt.real[id] == nil {
			rt.insert(id)
		}
	case n < 4:
		rt.deleteRow(id)
	default:
		c := rt.columns[1+rt.r.Intn(len(rt.columns)-1)]
		sets := map[string]string{}
		if c != rt.col("v") {
			sets[c] = rt.value(c)
		}
		if c == rt.col("v") || rt.r.Intn(3) > 0 { // a third of the changes does not touch the scan column
			sets[rt.col("v")] = rt.newV()
		}
		var parts []string
		for _, c := range slices.Sorted(maps.Keys(sets)) {
			parts = append(parts, c+" = "+rt.literal(c, sets[c]))
			rt.real[id][c] = sets[c]
		}
		rt.exec(fmt.Sprintf("UPDATE accounts SET %s WHERE id = %d", strings.Join(parts, ", "), id))
	}
}

// changeColumns ticks a column off or on, adds one, or drops one.
func (rt *randomTest) changeColumns() {
	switch rt.r.Intn(4) {
	case 0, 1:
		c := rt.columns[1+rt.r.Intn(len(rt.columns)-1)]
		rt.off[c] = !rt.off[c]
		rt.log = append(rt.log, fmt.Sprintf("-- column %s monitored: %v", c, !rt.off[c]))
		rt.f.column(rt.mapping, c, !rt.off[c])
	case 2:
		if len(rt.columns) > 8 {
			return
		}
		rt.nextCol++
		c, def, value := rt.col(fmt.Sprintf("extra%d", rt.nextCol)), "", null
		if rt.d.withValues && rt.r.Intn(2) == 0 {
			def, value = " DEFAULT 7", "7"
		}
		rt.exec(fmt.Sprintf(rt.d.addColumn, c, def))
		rt.columns = append(rt.columns, c)
		for _, row := range rt.real {
			row[c] = value
		}
	case 3:
		if len(rt.columns) <= 5 {
			return
		}
		c := rt.columns[len(rt.columns)-1]
		rt.exec("ALTER TABLE accounts DROP COLUMN " + c)
		rt.columns = rt.columns[:len(rt.columns)-1]
		for _, row := range rt.real {
			delete(row, c)
		}
	}
}

func (rt *randomTest) set(strategy string) {
	column := ""
	if strategy == "watermark" {
		column = rt.col("v")
	}
	rt.log = append(rt.log, "-- strategy "+strategy)
	if err := rt.f.st.UpdateTableScanSettings(rt.f.ctx, rt.mapping, strategy, column, rt.every, nil, false); err != nil {
		rt.t.Fatal(err)
	}
	rt.strategy = strategy
}

func (rt *randomTest) monitor(on bool) {
	rt.log = append(rt.log, fmt.Sprintf("-- table monitored: %v", on))
	m, err := rt.f.st.GetTableMapping(rt.f.ctx, rt.mapping)
	if err != nil {
		rt.t.Fatal(err)
	}
	m.IsMonitored = on
	if _, err := rt.f.st.UpsertTableMapping(rt.f.ctx, *m); err != nil {
		rt.t.Fatal(err)
	}
}

func (rt *randomTest) monitored() []string {
	return slices.DeleteFunc(slices.Clone(rt.columns), func(c string) bool { return rt.off[c] })
}

func only(row recordRow, cols []string) recordRow {
	out := recordRow{}
	for _, c := range cols {
		if v, ok := row[c]; ok {
			out[c] = v
		}
	}
	return out
}

type reportedChange struct {
	id       int
	kind     string
	old, new recordRow
}

// newEvents reads what FinDiff recorded since the last call, in the order it was recorded.
func (rt *randomTest) newEvents() []reportedChange {
	rt.t.Helper()
	rows, err := rt.f.st.DB().Query(`SELECT rowid, change_type, row_primary_key, COALESCE(old_values_json, ''), COALESCE(new_values_json, '')
		FROM diff_events WHERE rowid > ? AND table_name = ? ORDER BY rowid`, rt.lastSeen, rt.d.qualified)
	if err != nil {
		rt.t.Fatal(err)
	}
	defer rows.Close()
	var out []reportedChange
	for rows.Next() {
		var e reportedChange
		var key, before, after string
		if err := rows.Scan(&rt.lastSeen, &e.kind, &key, &before, &after); err != nil {
			rt.t.Fatal(err)
		}
		e.id, err = strconv.Atoi(strings.Trim(strings.TrimPrefix(key, "pk:"), "\x1f"))
		if err != nil {
			rt.t.Fatalf("key %q: %v", key, err)
		}
		_ = json.Unmarshal([]byte(before), &e.old)
		_ = json.Unmarshal([]byte(after), &e.new)
		out = append(out, e)
	}
	rt.reported += len(out)
	return out
}

// scanAndCompare runs one scan and checks that it reports exactly what it had to.
func (rt *randomTest) scanAndCompare() {
	rt.t.Helper()
	first := rt.known == nil
	if rt.strategy == "watermark" {
		// FinDiff may stand a little lower than the newest value it has seen: after a scan that found
		// the checksum unchanged (only a switched-off column had changed) it reads those rows again.
		// Higher would mean rows it never reads.
		m, err := rt.f.st.GetTableMapping(rt.f.ctx, rt.mapping)
		if err != nil {
			rt.t.Fatal(err)
		}
		at, _ := strconv.Atoi(m.IncrementalCursor)
		if at > rt.cursor {
			rt.fail("the position is %d, but only rows up to %d were read", at, rt.cursor)
		}
		rt.cursor = at
	}
	results, err := rt.scan()
	if err != nil {
		rt.fail("scan: %v", err)
	}
	for _, r := range results {
		if r.Error != nil {
			rt.fail("scan of %s: %v", r.TableName, r.Error)
		}
	}
	rt.scans++
	m, err := rt.f.st.GetTableMapping(rt.f.ctx, rt.mapping)
	if err != nil {
		rt.t.Fatal(err)
	}
	whole := rt.strategy == "full" || m.RunsSinceReconcile == 0
	rt.log = append(rt.log, fmt.Sprintf("-- scan %d (%s, whole table: %v)", rt.scans, rt.strategy, whole))
	if m.RunsSinceReconcile > rt.every {
		rt.fail("%d scans without a full pass, %d allowed", m.RunsSinceReconcile, rt.every)
	}
	if !whole {
		rt.partial++
	}
	cols := rt.monitored()
	if !whole && !slices.Equal(cols, rt.knownCols) {
		rt.fail("the columns changed from %v to %v, but the table was not read as a whole", rt.knownCols, cols)
	}

	// Which rows was this scan able to look at?
	looked := func(id int) bool {
		switch {
		case whole:
			return true
		case rt.strategy == "watermark":
			row := rt.real[id]
			if row == nil {
				return false
			}
			v, err := strconv.Atoi(row[rt.col("v")])
			return rt.cursor == 0 || (err == nil && v > rt.cursor)
		case rt.strategy == "oracle_scn":
			return rt.real[id] != nil
		}
		return true // a change feed names every changed row, also the deleted ones
	}

	want := map[int]string{}
	ids := map[int]bool{}
	for id := range rt.known {
		ids[id] = true
	}
	for id := range rt.real {
		ids[id] = true
	}
	shared := slices.DeleteFunc(slices.Clone(cols), func(c string) bool { return !slices.Contains(rt.knownCols, c) })
	before := maps.Clone(rt.known)
	for id := range ids {
		if !looked(id) {
			continue
		}
		was, is := rt.known[id], rt.real[id]
		switch {
		case first:
		case was == nil && is != nil:
			want[id] = "INSERT"
		case was != nil && is == nil:
			want[id] = "DELETE"
		case !maps.Equal(only(was, shared), only(is, shared)):
			want[id] = "UPDATE"
		}
	}

	got := map[int]string{}
	for _, e := range rt.newEvents() {
		if got[e.id] != "" {
			rt.fail("row %d was reported twice", e.id)
		}
		got[e.id] = e.kind
		old := maps.Clone(before[e.id])
		maps.DeleteFunc(old, func(c string, _ string) bool { return rt.off[c] }) // switched off since: not shown
		if e.kind != "INSERT" && !maps.Equal(e.old, old) {
			rt.fail("row %d: old values %v, want %v", e.id, e.old, old)
		}
		if e.kind != "DELETE" && !maps.Equal(e.new, only(rt.real[e.id], cols)) {
			rt.fail("row %d: new values %v, want %v", e.id, e.new, only(rt.real[e.id], cols))
		}
	}
	if !maps.Equal(got, want) {
		rt.fail("reported %v, want %v", got, want)
	}

	if first {
		rt.known = map[int]recordRow{}
	}
	top := 0
	for id := range ids {
		if !looked(id) {
			continue
		}
		if is := rt.real[id]; is != nil {
			rt.known[id] = only(is, cols)
			if v, err := strconv.Atoi(is[rt.col("v")]); err == nil {
				top = max(top, v)
			}
		} else {
			delete(rt.known, id)
		}
	}
	if whole || top > 0 {
		rt.cursor = top
	}
	rt.knownCols = cols
}

// run is the exact comparison: after every scan the reported changes must be the recorded ones.
func (rt *randomTest) run(rounds int, strategies []string, between func()) {
	rt.scanAndCompare()
	for i := 0; i < rounds; i++ {
		for n := rt.r.Intn(5); n > 0; n-- {
			rt.changeRow()
		}
		if rt.r.Intn(6) == 0 {
			rt.changeColumns()
		}
		if rt.r.Intn(25) == 0 {
			rt.set(strategies[rt.r.Intn(len(strategies))])
		}
		if between != nil {
			between()
		}
		if rt.r.Intn(25) == 0 { // the table is paused for a while
			rt.monitor(false)
			for n := 0; n < 3; n++ {
				rt.changeRow()
				if between != nil {
					between()
				}
				if _, err := rt.scan(); err != nil {
					rt.fail("%v", err)
				}
			}
			rt.monitor(true)
		}
		rt.scanAndCompare()
	}
	// Quiet at the end: whatever the partial scans could not see must come out by the next full pass.
	for i := 0; i <= rt.every+1; i++ {
		rt.scanAndCompare()
	}
	for id := range rt.real {
		if !maps.Equal(rt.known[id], only(rt.real[id], rt.monitored())) {
			rt.fail("row %d was never brought up to date", id)
		}
	}
	if len(rt.known) != len(rt.real) {
		rt.fail("FinDiff knows %d rows, the table has %d", len(rt.known), len(rt.real))
	}
	rt.t.Logf("%d scans, %d of them of the changed rows only: %d changes reported, all as recorded", rt.scans, rt.partial, rt.reported)
}

const accountsSchema = `CREATE TABLE accounts (id INTEGER PRIMARY KEY, amount INTEGER, note TEXT, v INTEGER, price INTEGER)`

func TestRandomChangesAreReportedExactly(t *testing.T) {
	for _, strategy := range []string{"full", "watermark"} {
		t.Run(strategy, func(t *testing.T) {
			for seed := int64(1); seed <= 4; seed++ {
				rt := newRandomTest(t, newSource(t, accountsSchema), sqliteDialect, randomSeed(t, seed), strategy)
				rt.run(randomRounds(120), []string{"full", "watermark"}, nil)
			}
		})
	}
}

// triggerFeed turns a SQLite table into one with a change feed: triggers note which rows changed,
// as SQL Server Change Tracking does.
type triggerFeed struct {
	adapters.DBAdapter
	src *sql.DB
}

const triggerFeedSchema = accountsSchema + `;
	CREATE TABLE changes (version INTEGER PRIMARY KEY AUTOINCREMENT, id INTEGER);
	CREATE TRIGGER i AFTER INSERT ON accounts BEGIN INSERT INTO changes (id) VALUES (NEW.id); END;
	CREATE TRIGGER u AFTER UPDATE ON accounts BEGIN INSERT INTO changes (id) VALUES (NEW.id); END;
	CREATE TRIGGER d AFTER DELETE ON accounts BEGIN INSERT INTO changes (id) VALUES (OLD.id); END;`

func (a *triggerFeed) MaxValue(ctx context.Context, table, column string) (interface{}, error) {
	return a.DBAdapter.(adapters.MaxValueReader).MaxValue(ctx, table, column)
}

func (a *triggerFeed) SupportsChangeTracking(context.Context, string) (bool, error) { return true, nil }

func (a *triggerFeed) CurrentChangeVersion(ctx context.Context) (v int64, err error) {
	err = a.src.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM changes`).Scan(&v)
	return v, err
}

func (a *triggerFeed) FetchRowsChangedSinceVersion(ctx context.Context, table string, _ []string, since int64) ([]adapters.ChangedRow, int64, error) {
	version, err := a.CurrentChangeVersion(ctx)
	if err != nil {
		return nil, 0, err
	}
	all, err := a.FetchTableRows(ctx, table)
	if err != nil {
		return nil, 0, err
	}
	present := map[string]map[string]interface{}{}
	for _, row := range all {
		present[common.Normalize(row["id"])] = row
	}
	ids, err := a.src.QueryContext(ctx, `SELECT DISTINCT id FROM changes WHERE version > ?`, since)
	if err != nil {
		return nil, 0, err
	}
	defer ids.Close()
	var out []adapters.ChangedRow
	for ids.Next() {
		var id int64
		if err := ids.Scan(&id); err != nil {
			return nil, 0, err
		}
		row := present[common.Normalize(id)]
		out = append(out, adapters.ChangedRow{PrimaryKey: map[string]interface{}{"id": id}, Deleted: row == nil, Data: row})
	}
	return out, version, ids.Err()
}

func (f *sourceFixture) adapter() adapters.DBAdapter {
	f.t.Helper()
	cfg, err := f.st.GetMonitoredDatabase(f.ctx, f.db)
	if err != nil {
		f.t.Fatal(err)
	}
	conn, err := f.box.DecryptConnection(cfg.ConnectionStringEncrypted)
	if err != nil {
		f.t.Fatal(err)
	}
	a, err := registry.New(cfg.EngineType, conn)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { a.Close() })
	return a
}

// scanThrough scans the table accounts as a scheduled scan does, but reads it through a.
func (f *sourceFixture) scanThrough(a adapters.DBAdapter, mapping string) SnapshotResult {
	f.t.Helper()
	cfg, err := f.st.GetMonitoredDatabase(f.ctx, f.db)
	if err != nil {
		f.t.Fatal(err)
	}
	m, err := f.st.GetTableMapping(f.ctx, mapping)
	if err != nil {
		f.t.Fatal(err)
	}
	tables, err := a.GetMetadata(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	meta := map[string]adapters.TableMetadata{}
	for _, t := range tables {
		meta[t.QualifiedName()] = t
	}
	if !m.IsMonitored {
		return SnapshotResult{}
	}
	return f.svc.snapshotTable(f.ctx, a, cfg, *m, meta)
}

func TestRandomChangesWithAChangeFeed(t *testing.T) {
	for seed := int64(1); seed <= 6; seed++ {
		f := newSource(t, triggerFeedSchema)
		rt := newRandomTest(t, f, sqliteDialect, randomSeed(t, seed), "mssql_change_tracking")
		feed := &triggerFeed{DBAdapter: f.adapter(), src: f.src}
		rt.scan = func() ([]SnapshotResult, error) {
			return []SnapshotResult{f.scanThrough(feed, rt.mapping)}, nil
		}
		rt.run(randomRounds(120), []string{"mssql_change_tracking", "mssql_change_tracking", "watermark"}, nil)
		if rt.partial == 0 {
			t.Fatal("the feed was never used")
		}
	}
}

// What the review found: after a column came back, its first change in each row was swallowed.
func TestAChangeFeedReportsAColumnThatCameBack(t *testing.T) {
	f := newSource(t, triggerFeedSchema+`INSERT INTO accounts (id, price) VALUES (1, 100), (2, 200)`)
	m := f.mapTable(f.db, "accounts")
	if err := f.st.UpdateTableScanSettings(f.ctx, m, "mssql_change_tracking", "", 20, nil, false); err != nil {
		t.Fatal(err)
	}
	feed := &triggerFeed{DBAdapter: f.adapter(), src: f.src}
	scan := func(want int) {
		t.Helper()
		if r := f.scanThrough(feed, m); r.Error != nil || r.DiffCount != want {
			t.Fatalf("%d changes, want %d (%v)", r.DiffCount, want, r.Error)
		}
	}
	scan(0)
	f.column(m, "price", false)
	scan(0)
	f.column(m, "price", true)
	scan(0)
	f.exec(`UPDATE accounts SET price = 777 WHERE id = 1`)
	scan(1)
	f.exec(`ALTER TABLE accounts ADD COLUMN lim INTEGER`)
	scan(0)
	f.exec(`UPDATE accounts SET lim = 5000 WHERE id = 2`)
	scan(1)
}

// disturbedAdapter reads a real database, but lets the table change between two pages, loses the
// connection now and then, and has a checksum like the big engines.
type disturbedAdapter struct {
	adapters.DBAdapter
	between func() error
}

func (a *disturbedAdapter) TableChecksum(ctx context.Context, table string, _ []string) (int64, string, error) {
	rows, err := a.DBAdapter.FetchTableRows(ctx, table)
	return int64(len(rows)), common.TableHash(rows), err
}

func (a *disturbedAdapter) FetchTableRowsPage(ctx context.Context, table string, cols []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	if err := a.between(); err != nil {
		return nil, err
	}
	return a.DBAdapter.FetchTableRowsPage(ctx, table, cols, after, limit)
}

func (a *disturbedAdapter) MaxValue(ctx context.Context, table, column string) (interface{}, error) {
	return a.DBAdapter.(adapters.MaxValueReader).MaxValue(ctx, table, column)
}

// replica is the table as somebody would know it who only reads FinDiff's history.
type replica map[int]recordRow

func (p replica) apply(rt *randomTest) {
	rt.t.Helper()
	for _, e := range rt.newEvents() {
		rt.log = append(rt.log, fmt.Sprintf("-- reported %s of %d: %v -> %v", e.kind, e.id, e.old, e.new))
		have := p[e.id]
		switch {
		case e.kind == "INSERT" && have != nil:
			rt.fail("row %d reported as new, but it was there", e.id)
		case e.kind != "INSERT" && !maps.Equal(have, e.old):
			rt.fail("row %d: reported old values %v, the history before says %v", e.id, e.old, have)
		case e.kind == "UPDATE" && maps.Equal(e.old, e.new):
			rt.fail("row %d: an update that changes nothing", e.id)
		}
		if e.kind == "DELETE" {
			delete(p, e.id)
		} else {
			p[e.id] = e.new
		}
	}
}

func (p replica) mustEqual(rt *randomTest) {
	rt.t.Helper()
	for id, row := range rt.real {
		if !maps.Equal(p[id], row) {
			rt.fail("row %d is %v, the history says %v", id, row, p[id])
		}
	}
	if len(p) != len(rt.real) {
		rt.fail("the table has %d rows, the history says %d", len(rt.real), len(p))
	}
}

// Writes during a scan and scans that break off half-way: what one scan reports is then a matter of
// luck, but the history must stay free of contradictions, and once the table is quiet it must lead
// to exactly the rows that are there.
func TestRandomChangesDuringAndBrokenScans(t *testing.T) {
	old := scanPageSize
	scanPageSize = 3
	defer func() { scanPageSize = old }()

	for _, strategy := range []string{"full", "watermark"} {
		t.Run(strategy, func(t *testing.T) {
			for seed := int64(1); seed <= 4; seed++ {
				f := newSource(t, accountsSchema)
				rt := newRandomTest(t, f, sqliteDialect, randomSeed(t, seed), strategy)
				quiet := false
				a := &disturbedAdapter{DBAdapter: f.adapter(), between: func() error {
					if quiet {
						return nil
					}
					if rt.r.Intn(3) == 0 {
						rt.changeRow()
					}
					if rt.r.Intn(12) == 0 {
						rt.log = append(rt.log, "-- connection lost")
						return fmt.Errorf("connection reset by peer")
					}
					return nil
				}}
				scan := func() error {
					rt.scans++
					rt.log = append(rt.log, fmt.Sprintf("-- scan %d", rt.scans))
					return f.scanThrough(a, rt.mapping).Error
				}
				quiet = true
				if err := scan(); err != nil {
					t.Fatal(err)
				}
				history := replica(rt.copyOfTable())
				for round := 0; round < randomRounds(150); round++ {
					quiet = false
					before := rt.copyOfTable()
					for n := rt.r.Intn(3); n > 0; n-- {
						rt.changeRow()
					}
					_ = scan()
					history.apply(rt)
					if rt.r.Intn(3) == 0 {
						rt.restore(before)
					}
					if round%10 != 9 {
						continue
					}
					quiet = true
					for i := 0; i <= rt.every+1; i++ {
						if err := scan(); err != nil {
							rt.fail("quiet scan: %v", err)
						}
						history.apply(rt)
					}
					history.mustEqual(rt)
				}
				t.Logf("%d scans, %d changes", rt.scans, rt.reported)
			}
		})
	}
}
