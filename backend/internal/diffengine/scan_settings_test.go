// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// sourceFixture is a real SQLite database monitored by a real Service.
type sourceFixture struct {
	t   *testing.T
	ctx context.Context
	st  *store.Store
	svc *Service
	box *crypto.Box
	src *sql.DB
	db  string
}

func newSource(t *testing.T, schema string) *sourceFixture {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := crypto.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f := &sourceFixture{t: t, ctx: context.Background(), st: st, box: box, svc: NewService(st, box, telemetry.New(st), nil, nil)}
	f.db, f.src = f.addDatabase("a", schema)
	return f
}

func (f *sourceFixture) addDatabase(name, schema string) (string, *sql.DB) {
	f.t.Helper()
	path := filepath.Join(f.t.TempDir(), name+".db")
	src, err := sql.Open("sqlite", path)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { src.Close() })
	if _, err := src.Exec(schema); err != nil {
		f.t.Fatal(err)
	}
	enc, err := f.box.Encrypt(path)
	if err != nil {
		f.t.Fatal(err)
	}
	id, err := f.st.CreateMonitoredDatabase(f.ctx, store.MonitoredDatabase{Name: name, EngineType: "sqlite", ConnectionStringEncrypted: enc, SnapshotIntervalSeconds: 900, IsActive: true})
	if err != nil {
		f.t.Fatal(err)
	}
	return id, src
}

func (f *sourceFixture) mapTable(db, table string) string {
	f.t.Helper()
	id, err := f.st.UpsertTableMapping(f.ctx, store.TableMapping{DatabaseID: db, RawTableName: table, IsMonitored: true})
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *sourceFixture) column(mappingID, column string, monitored bool) {
	f.t.Helper()
	if _, err := f.st.UpsertColumnMapping(f.ctx, store.ColumnMapping{TableMappingID: mappingID, RawColumnName: column, IsMonitored: monitored}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *sourceFixture) exec(q string) {
	f.t.Helper()
	if _, err := f.src.Exec(q); err != nil {
		f.t.Fatal(err)
	}
}

// scan runs a snapshot and returns the only table's result.
func (f *sourceFixture) scan() SnapshotResult {
	f.t.Helper()
	res, err := f.svc.SnapshotDatabase(f.ctx, f.db)
	if err != nil || len(res) != 1 || res[0].Error != nil {
		f.t.Fatalf("scan: %+v, %v", res, err)
	}
	return res[0]
}

func (f *sourceFixture) latest() store.DiffEvent {
	f.t.Helper()
	evs, err := f.st.ListDiffEvents(f.ctx, store.DiffEventFilter{DatabaseID: f.db, Limit: 1})
	if err != nil || len(evs) == 0 {
		f.t.Fatalf("no event: %v", err)
	}
	return evs[0]
}

const ratesSchema = `create table rates(id integer primary key, rate real, touched_by text, updated_at datetime);
	insert into rates values (1, 1.5, 'ann', '2026-01-01 10:00:00'), (2, 2.5, 'bob', '2026-01-01 11:00:00');`

func TestSwitchedOffColumnIsIgnored(t *testing.T) {
	f := newSource(t, ratesSchema)
	m := f.mapTable(f.db, "rates")
	f.column(m, "touched_by", false)
	f.scan()

	f.exec(`update rates set touched_by = 'zoe' where id = 1`)
	if r := f.scan(); r.DiffCount != 0 {
		t.Fatalf("a change in a switched-off column was reported: %+v", r)
	}
	f.exec(`update rates set touched_by = 'max', rate = 9 where id = 1`)
	if r := f.scan(); r.DiffCount != 1 {
		t.Fatalf("a real change was missed: %+v", r)
	}
	if ev := f.latest(); strings.Contains(ev.OldValuesJSON+ev.NewValuesJSON, "touched_by") {
		t.Fatalf("the switched-off column is still shown: %s -> %s", ev.OldValuesJSON, ev.NewValuesJSON)
	}
}

// FinDiff's copy still holds the column when it is switched off, also after an update from 1.1.1.
func TestAColumnSwitchedOffLaterIsNotShownAsEmptied(t *testing.T) {
	f := newSource(t, ratesSchema+`create table log(what text, touched_by text); insert into log values ('a', 'ann'), ('b', 'bob');`)
	m, l := f.mapTable(f.db, "rates"), f.mapTable(f.db, "log")
	scan := func() {
		t.Helper()
		res, err := f.svc.SnapshotDatabase(f.ctx, f.db)
		for _, r := range res {
			err = errors.Join(err, r.Error)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	scan()
	f.column(m, "touched_by", false)
	f.column(l, "touched_by", false)
	f.exec(`update rates set rate = 9 where id = 1; delete from rates where id = 2; delete from log where what = 'a'`)
	scan()
	evs, err := f.st.ListDiffEvents(f.ctx, store.DiffEventFilter{DatabaseID: f.db, Limit: 10})
	if err != nil || len(evs) != 3 {
		t.Fatalf("%d events, want 3 (%v)", len(evs), err)
	}
	for _, ev := range evs {
		if strings.Contains(ev.OldValuesJSON, "touched_by") {
			t.Errorf("%s %s still shows the switched-off column: %s -> %s", ev.TableName, ev.ChangeType, ev.OldValuesJSON, ev.NewValuesJSON)
		}
	}
}

func TestSwitchingAColumnOffAndOnReportsNothing(t *testing.T) {
	f := newSource(t, ratesSchema)
	m := f.mapTable(f.db, "rates")
	f.scan()
	for _, on := range []bool{false, true} {
		f.column(m, "touched_by", on)
		if r := f.scan(); r.DiffCount != 0 || r.Rebaselined != 2 {
			t.Fatalf("monitored=%v: %+v", on, r)
		}
	}
	f.exec(`update rates set touched_by = 'zoe' where id = 1`)
	if r := f.scan(); r.DiffCount != 1 {
		t.Fatalf("switched back on, but its change was missed: %+v", r)
	}
}

func TestPrimaryKeyCannotBeSwitchedOff(t *testing.T) {
	f := newSource(t, ratesSchema)
	f.column(f.mapTable(f.db, "rates"), "id", false)
	f.scan()
	f.exec(`insert into rates values (3, 3, 'x', null)`)
	if f.scan(); !strings.Contains(f.latest().NewValuesJSON, `"id":"3"`) {
		t.Fatalf("the key is missing: %s", f.latest().NewValuesJSON)
	}
}

func TestSwitchedOffColumnWithoutPrimaryKey(t *testing.T) {
	f := newSource(t, `create table log(what text, at text); insert into log values ('a', '1'), ('b', '2');`)
	m := f.mapTable(f.db, "log")
	f.scan()
	f.column(m, "at", false)
	f.exec(`update log set at = '9'`)
	if r := f.scan(); r.DiffCount != 0 {
		t.Fatalf("%+v", r)
	}
	f.exec(`update log set what = 'c' where what = 'a'`)
	if r := f.scan(); r.DiffCount != 2 { // no key: a delete and an insert
		t.Fatalf("%+v", r)
	}
}

func TestDriftIgnoresAColumnSwitchedOffOnEitherSide(t *testing.T) {
	f := newSource(t, ratesSchema)
	f.mapTable(f.db, "rates")
	other, otherSrc := f.addDatabase("b", ratesSchema)
	f.column(f.mapTable(other, "rates"), "touched_by", false)
	if _, err := otherSrc.Exec(`update rates set touched_by = 'someone else'`); err != nil {
		t.Fatal(err)
	}
	drift, err := f.svc.CompareDatabases(f.ctx, f.db, other)
	if err != nil || len(drift) != 1 || len(drift[0].Rows) != 0 {
		t.Fatalf("%+v, %v", drift, err)
	}
	if _, err := otherSrc.Exec(`update rates set rate = 7 where id = 2`); err != nil {
		t.Fatal(err)
	}
	if drift, _ = f.svc.CompareDatabases(f.ctx, f.db, other); len(drift[0].Rows) != 1 {
		t.Fatalf("%+v", drift)
	}
}

func TestWatermarkReadsOnlyNewRowsRightAfterTheFullScan(t *testing.T) {
	f := newSource(t, ratesSchema)
	m := f.mapTable(f.db, "rates")
	f.scan()
	if err := f.st.UpdateTableScanSettings(f.ctx, m, "watermark", "updated_at", 20, nil, false); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(); r.RowCount != 2 || r.DiffCount != 0 {
		t.Fatalf("a new strategy starts with a full scan: %+v", r)
	}
	// Same day as the newest row: the cursor has to be in the database's own notation.
	f.exec(`update rates set rate = 5, updated_at = '2026-01-01 12:00:00' where id = 1`)
	if r := f.scan(); r.RowCount != 1 || r.DiffCount != 1 {
		t.Fatalf("want exactly the changed row read and reported: %+v", r)
	}
	if r := f.scan(); r.RowCount != 0 {
		t.Fatalf("nothing changed, nothing should be read: %+v", r)
	}
}

func TestChangingTheStrategyDropsTheOldCursor(t *testing.T) {
	f := newSource(t, ratesSchema)
	m := f.mapTable(f.db, "rates")
	set := func(strategy, col string) store.TableMapping {
		if err := f.st.UpdateTableScanSettings(f.ctx, m, strategy, col, 20, nil, false); err != nil {
			t.Fatal(err)
		}
		got, err := f.st.GetTableMapping(f.ctx, m)
		if err != nil || got == nil {
			t.Fatal(err)
		}
		return *got
	}
	set("watermark", "updated_at")
	if err := f.st.UpdateIncrementalScanState(f.ctx, store.TableMapping{ID: m, ScanStrategy: "watermark", WatermarkColumn: "updated_at"}, "2026", 3); err != nil {
		t.Fatal(err)
	}
	if got := set("watermark", "updated_at"); got.IncrementalCursor != "2026" || got.RunsSinceReconcile != 3 {
		t.Fatalf("saving the same settings moved the cursor: %+v", got)
	}
	if got := set("watermark", "id"); got.IncrementalCursor != "" || got.RunsSinceReconcile != 20 {
		t.Fatalf("the old cursor was kept for another column: %+v", got)
	}
}

func TestOnlyDueTablesAreScanned(t *testing.T) {
	now := time.Now()
	day, minute := 86400, 60
	tables := []store.TableMapping{{RawTableName: "default"}, {RawTableName: "daily", SnapshotIntervalSeconds: &day}, {RawTableName: "fast", SnapshotIntervalSeconds: &minute}, {RawTableName: "new", SnapshotIntervalSeconds: &day}}
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	names := func(ms []store.TableMapping) string {
		var out []string
		for _, m := range ms {
			out = append(out, m.RawTableName)
		}
		return strings.Join(out, ",")
	}
	last := map[string]time.Time{"default": ago(5 * time.Minute), "daily": ago(20 * time.Hour), "fast": ago(59 * time.Second)}
	if got := names(dueTables(tables, 900, last, now)); got != "fast,new" {
		t.Fatalf("got %s", got)
	}
	last = map[string]time.Time{"default": ago(15 * time.Minute), "daily": ago(24 * time.Hour), "fast": ago(0), "new": ago(time.Hour)}
	if got := names(dueTables(tables, 900, last, now)); got != "default,daily" {
		t.Fatalf("got %s", got)
	}
	if got := names(dueTables(tables[:1], 900, map[string]time.Time{"default": now}, now)); got != "default" {
		t.Fatalf("without own intervals the job's pace decides: got %s", got)
	}
}

func TestScheduledScanSkipsATableThatIsNotDue(t *testing.T) {
	f := newSource(t, ratesSchema)
	m := f.mapTable(f.db, "rates")
	day := 86400
	if err := f.st.UpdateTableScanSettings(f.ctx, m, "full", "", 20, &day, false); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{1, 0} {
		res, err := f.svc.SnapshotDatabaseIfIdle(f.ctx, f.db)
		if err != nil || len(res) != want {
			t.Fatalf("run %d: %d table(s) scanned, want %d (%v)", i+1, len(res), want, err)
		}
	}
}
