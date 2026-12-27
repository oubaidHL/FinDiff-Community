// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// scanFixture is a real FinDiff store watching a real SQLite file.
type scanFixture struct {
	t   *testing.T
	st  *store.Store
	svc *Service
	src *sql.DB
	db  string
	ctx context.Context
}

func newScanFixture(t *testing.T) *scanFixture {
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
	f := &scanFixture{t: t, st: st, svc: NewService(st, box, telemetry.New(st), nil, nil), ctx: context.Background()}
	f.db, f.src = f.addDatabase("ledger")
	return f
}

func (f *scanFixture) addDatabase(name string) (string, *sql.DB) {
	f.t.Helper()
	path := filepath.Join(f.t.TempDir(), name+".db")
	src, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { src.Close() })
	if _, err := src.Exec(`PRAGMA user_version = 1`); err != nil {
		f.t.Fatal(err)
	}
	enc, err := f.svc.box.Encrypt(path)
	if err != nil {
		f.t.Fatal(err)
	}
	id, err := f.st.CreateMonitoredDatabase(f.ctx, store.MonitoredDatabase{Name: name, EngineType: "sqlite", ConnectionStringEncrypted: enc})
	if err != nil {
		f.t.Fatal(err)
	}
	return id, src
}

func (f *scanFixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.src.Exec(q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

func (f *scanFixture) monitor(table string) string {
	f.t.Helper()
	id, err := f.st.UpsertTableMapping(f.ctx, store.TableMapping{DatabaseID: f.db, RawTableName: table, IsMonitored: true})
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *scanFixture) scan() SnapshotResult {
	f.t.Helper()
	res, err := f.svc.SnapshotDatabase(f.ctx, f.db)
	if err != nil {
		f.t.Fatal(err)
	}
	if len(res) != 1 {
		f.t.Fatalf("%d results, want 1", len(res))
	}
	if res[0].Error != nil {
		f.t.Fatal(res[0].Error)
	}
	return res[0]
}

// counts returns how many events of each type the history holds.
func (f *scanFixture) counts() map[string]int {
	f.t.Helper()
	evs, err := f.st.ListDiffEvents(f.ctx, store.DiffEventFilter{})
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]int{}
	for _, e := range evs {
		out[e.ChangeType]++
	}
	return out
}

func (f *scanFixture) wantCounts(ins, upd, del int) {
	f.t.Helper()
	got := f.counts()
	if got["INSERT"] != ins || got["UPDATE"] != upd || got["DELETE"] != del {
		f.t.Fatalf("history has %v, want INSERT:%d UPDATE:%d DELETE:%d", got, ins, upd, del)
	}
}

// pagedAdapter serves rows with an integer id from memory and can fail on a chosen page.
type pagedAdapter struct {
	adapters.DBAdapter
	rows     []map[string]interface{}
	failPage int    // 1-based; 0 = never
	onFail   func() // called when it fails
	page     int
}

func (a *pagedAdapter) TableChecksum(context.Context, string, []string) (int64, string, error) {
	return 0, "", adapters.ErrChecksumNotSupported
}

func (a *pagedAdapter) FetchTableRowsPage(_ context.Context, _ string, _ []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	a.page++
	if a.page == a.failPage {
		if a.onFail != nil {
			a.onFail()
		}
		return nil, errors.New("connection reset by peer")
	}
	start := int64(0)
	if after != nil {
		start, _ = strconv.ParseInt(fmt.Sprint(after["id"]), 10, 64) // a key, or a stored position
	}
	var out []map[string]interface{}
	for _, r := range a.rows {
		if r["id"].(int64) > start && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func pagedRows(n int, amount string) []map[string]interface{} {
	rows := make([]map[string]interface{}, n)
	for i := range rows {
		rows[i] = map[string]interface{}{"id": int64(i + 1), "amount": amount}
	}
	return rows
}

func (f *scanFixture) scanPaged(ctx context.Context, a *pagedAdapter, mappingID string) SnapshotResult {
	f.t.Helper()
	dbCfg, _ := f.st.GetMonitoredDatabase(f.ctx, f.db)
	maps, _ := f.st.ListTableMappings(f.ctx, f.db)
	for _, m := range maps {
		if m.ID == mappingID {
			meta := map[string]adapters.TableMetadata{m.RawTableName: {TableName: m.RawTableName, Columns: []adapters.ColumnMetadata{{ColumnName: "id", IsPrimaryKey: true}, {ColumnName: "amount"}}}}
			return f.svc.snapshotTable(ctx, a, dbCfg, m, meta)
		}
	}
	f.t.Fatal("no mapping")
	return SnapshotResult{}
}

func TestChangesSeenBeforeAScanFailsAreNotLost(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("payments")
	n := scanPageSize + 10
	if r := f.scanPaged(f.ctx, &pagedAdapter{rows: pagedRows(n, "10.00")}, id); r.Error != nil || !r.FirstEver {
		t.Fatalf("baseline: %+v", r)
	}

	// Row 1 (first page) changes, and the connection drops while reading the second page.
	changed := pagedRows(n, "10.00")
	changed[0]["amount"] = "99.00"
	if r := f.scanPaged(f.ctx, &pagedAdapter{rows: changed, failPage: 2}, id); r.Error == nil {
		t.Fatal("the scan should have failed")
	}
	// The next scan works. The change must be in the history, exactly once.
	if r := f.scanPaged(f.ctx, &pagedAdapter{rows: changed}, id); r.Error != nil {
		t.Fatal(r.Error)
	}
	f.wantCounts(0, 1, 0)
}

func TestAFailedScanNeverReportsUnreadRowsAsDeleted(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("payments")
	n := scanPageSize + 10
	f.scanPaged(f.ctx, &pagedAdapter{rows: pagedRows(n, "1")}, id)
	f.scanPaged(f.ctx, &pagedAdapter{rows: pagedRows(n, "1"), failPage: 2}, id)
	f.wantCounts(0, 0, 0)
}

func TestTwoScansAtOnceReportEachChangeOnce(t *testing.T) {
	f := newScanFixture(t)
	f.exec(`CREATE TABLE payments (id INTEGER PRIMARY KEY, amount TEXT)`)
	f.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 6000) INSERT INTO payments SELECT i, '10.00' FROM n`)
	f.monitor("payments")
	f.scan()
	f.exec(`UPDATE payments SET amount = '11.00' WHERE id % 500 = 0`) // 12 rows
	f.exec(`DELETE FROM payments WHERE id IN (5, 5001)`)
	f.exec(`INSERT INTO payments VALUES (20000, '5.00')`)

	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.svc.SnapshotDatabase(f.ctx, f.db); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	f.wantCounts(1, 12, 2)
}

func TestDuplicateRowsWithoutAPrimaryKeyAreCounted(t *testing.T) {
	f := newScanFixture(t)
	f.exec(`CREATE TABLE fees (label TEXT, amount TEXT)`)
	f.exec(`INSERT INTO fees VALUES ('card fee', '1.50'), ('card fee', '1.50'), ('wire', '9.00')`)
	f.monitor("fees")
	f.scan()
	f.exec(`INSERT INTO fees VALUES ('card fee', '1.50')`) // a third identical fee: real money
	f.scan()
	f.wantCounts(1, 0, 0)
	f.exec(`DELETE FROM fees WHERE label = 'card fee'`)
	f.scan()
	f.wantCounts(1, 0, 3)
}

func TestAnUnchangedTableWithoutAPrimaryKeyDoesNotGrowTheStore(t *testing.T) {
	f := newScanFixture(t)
	f.exec(`CREATE TABLE fees (label TEXT, amount TEXT)`)
	f.exec(`INSERT INTO fees VALUES ('a', '1'), ('b', '2')`)
	f.monitor("fees")
	for i := 0; i < 5; i++ {
		f.scan()
	}
	var n int
	if err := f.st.DB().QueryRow(`SELECT COUNT(*) FROM snapshot_rows`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("%d stored rows for a 2-row table", n)
	}
	f.exec(`INSERT INTO fees VALUES ('c', '3')`)
	f.scan()
	f.wantCounts(1, 0, 0)
}

func TestIncrementalScanOfMoreRowsThanSQLiteAllowsInOneQuery(t *testing.T) {
	f := newScanFixture(t)
	f.exec(`CREATE TABLE trades (id INTEGER PRIMARY KEY, amount TEXT)`)
	f.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 33000) INSERT INTO trades SELECT i, '1' FROM n`)
	id := f.monitor("trades")
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "watermark", "id", 100, nil, false); err != nil {
		t.Fatal(err)
	}
	f.scan()
	f.exec(`INSERT INTO trades VALUES (33001, '2')`)
	f.scan()
	f.wantCounts(1, 0, 0)
}

func TestChangingTheScanSettingsForgetsTheOldPosition(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("trades")
	set := func(strategy, col string) string {
		if err := f.st.UpdateTableScanSettings(f.ctx, id, strategy, col, 100, nil, false); err != nil {
			t.Fatal(err)
		}
		m, _ := f.st.ListTableMappings(f.ctx, f.db)
		return m[0].IncrementalCursor
	}
	set("watermark", "id")
	f.st.UpdateIncrementalScanState(f.ctx, store.TableMapping{ID: id, ScanStrategy: "watermark", WatermarkColumn: "id"}, "900", 3)
	if got := set("watermark", "id"); got != "900" {
		t.Fatalf("saving the same settings changed the position to %q", got)
	}
	if got := set("watermark", "updated_at"); got != "" {
		t.Fatalf("a position in column id (%q) was kept for column updated_at", got)
	}
	f.st.UpdateIncrementalScanState(f.ctx, store.TableMapping{ID: id, ScanStrategy: "watermark", WatermarkColumn: "updated_at"}, "900", 3)
	if got := set("mssql_change_tracking", ""); got != "" {
		t.Fatalf("a watermark position (%q) was kept as a change tracking version", got)
	}
}

func TestADeleteTheIncrementalScanCannotSeeIsReportedByTheNextFullPass(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("mem")
	const every = 3
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "watermark", "id", every, nil, false); err != nil {
		t.Fatal(err)
	}
	m := &memTable{engine: "postgres", keyed: true, checksum: true, rows: numberedRows(5, "1")}
	f.scanMemOK(m)
	m.rows = m.rows[1:] // row 1 is deleted, then the table stays quiet
	for i := 0; i < every+2; i++ {
		f.scanMemOK(m)
	}
	f.wantCounts(0, 0, 1)
}

func TestAScheduledScanIsSkippedWhileOneIsRunning(t *testing.T) {
	f := newScanFixture(t)
	release, err := f.svc.lockScan(f.ctx, f.db, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SnapshotDatabaseIfIdle(f.ctx, f.db); !errors.Is(err, ErrScanRunning) {
		t.Fatalf("got %v, want ErrScanRunning", err)
	}
	ctx, cancel := context.WithTimeout(f.ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := f.svc.SnapshotDatabase(ctx, f.db); !errors.Is(err, ErrScanRunning) {
		t.Fatalf("got %v, want ErrScanRunning", err)
	}
	release()
	if _, err := f.svc.SnapshotDatabaseIfIdle(f.ctx, f.db); err != nil {
		t.Fatal(err)
	}
}

func TestAFullPassKeepsThePositionOfAWatermarkScan(t *testing.T) {
	f := newScanFixture(t)
	f.exec(`CREATE TABLE trades (id INTEGER PRIMARY KEY, amount TEXT)`)
	f.exec(`INSERT INTO trades VALUES (1,'1'),(2,'2'),(3,'3')`)
	id := f.monitor("trades")
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "watermark", "id", 1, nil, false); err != nil {
		t.Fatal(err)
	}
	f.scan() // baseline
	f.scan() // incremental: reads up to id 3
	f.scan() // full pass
	f.exec(`INSERT INTO trades VALUES (4,'4')`)
	if r := f.scan(); r.RowCount != 1 || r.DiffCount != 1 {
		t.Fatalf("read %d rows and found %d changes, want 1 and 1", r.RowCount, r.DiffCount)
	}
}

func TestAddingAPrimaryKeyIsNotAChangeOfEveryRow(t *testing.T) {
	f := newScanFixture(t)
	f.exec(`CREATE TABLE fees (label TEXT, amount TEXT)`)
	f.exec(`INSERT INTO fees VALUES ('card', '1'), ('wire', '2'), ('cash', '3')`)
	f.monitor("fees")
	f.scan()
	// SQLite can only add a key by rebuilding the table; other engines have ALTER TABLE for it.
	f.exec(`CREATE TABLE fees2 (label TEXT PRIMARY KEY, amount TEXT)`)
	f.exec(`INSERT INTO fees2 SELECT * FROM fees`)
	f.exec(`DROP TABLE fees`)
	f.exec(`ALTER TABLE fees2 RENAME TO fees`)
	f.exec(`UPDATE fees SET amount = '9' WHERE label = 'wire'`)
	f.scan()
	f.wantCounts(0, 1, 0)

	// and back again
	f.exec(`CREATE TABLE fees2 (label TEXT, amount TEXT)`)
	f.exec(`INSERT INTO fees2 SELECT * FROM fees`)
	f.exec(`DROP TABLE fees`)
	f.exec(`ALTER TABLE fees2 RENAME TO fees`)
	f.exec(`DELETE FROM fees WHERE label = 'cash'`)
	f.scan()
	f.wantCounts(0, 1, 1)
	f.scan()
	f.wantCounts(0, 1, 1)
}

func TestAddingANewKeyColumnKeepsTheChangesOfThatInterval(t *testing.T) {
	f := newScanFixture(t)
	f.exec(`CREATE TABLE fees (label TEXT, amount TEXT)`)
	f.exec(`INSERT INTO fees VALUES ('card', '1'), ('card', '1'), ('wire', '2'), ('cash', '3'), ('gone', '4')`)
	f.monitor("fees")
	f.scan()
	f.exec(`CREATE TABLE fees2 (id INTEGER PRIMARY KEY, label TEXT, amount TEXT)`)
	f.exec(`UPDATE fees SET amount = '2.50' WHERE label = 'wire'`) // before the key: one row gone, one new
	f.exec(`DELETE FROM fees WHERE label = 'gone'`)
	f.exec(`INSERT INTO fees2 (label, amount) SELECT * FROM fees`)
	f.exec(`DROP TABLE fees`)
	f.exec(`ALTER TABLE fees2 RENAME TO fees`)
	if r := f.scan(); r.Unchanged || r.DiffCount != 3 {
		t.Fatalf("result %+v, want 3 changes", r)
	}
	f.wantCounts(1, 0, 2)
	if len(f.messages("TABLE_GAINED_KEY")) != 1 {
		t.Fatal("nobody was told that the table has a key now")
	}
	f.exec(`UPDATE fees SET amount = '9' WHERE label = 'cash'`)
	f.scan()
	f.wantCounts(1, 1, 2)
	var left int
	if err := f.st.DB().QueryRow(`SELECT COUNT(*) FROM snapshot_rows`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows of the old copy are left (%v)", left, err)
	}
}

func TestANewColumnIsNotAChangeOfEveryRowWithoutAPrimaryKey(t *testing.T) {
	f := newScanFixture(t)
	f.exec(`CREATE TABLE fees (label TEXT, amount TEXT)`)
	f.exec(`INSERT INTO fees VALUES ('card', '1'), ('card', '1'), ('wire', '2')`)
	f.monitor("fees")
	f.scan()
	f.exec(`ALTER TABLE fees ADD COLUMN note TEXT DEFAULT 'n'`)
	f.exec(`DELETE FROM fees WHERE label = 'wire'`) // a real change in the same interval
	f.scan()
	f.wantCounts(0, 0, 1)
	f.scan()
	f.wantCounts(0, 0, 1)
}

func (f *scanFixture) setPosition(id, position string, runs int) {
	f.t.Helper()
	m, err := f.st.GetTableMapping(f.ctx, id)
	if err == nil {
		err = f.st.UpdateIncrementalScanState(f.ctx, *m, position, runs)
	}
	if err != nil {
		f.t.Fatal(err)
	}
}
