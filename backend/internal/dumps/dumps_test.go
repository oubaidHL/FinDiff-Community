// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

const schemaSQL = `
create table clients(id integer primary key, name text not null, photo blob, score real);
create table loans(id integer primary key, client_id integer not null references clients(id), amount numeric, opened text);
create table audit_trail(ts text, msg text);`

type env struct {
	t   *testing.T
	st  *store.Store
	box *crypto.Box
	svc *Service
	dir string
	ctx context.Context
}

func newEnv(t *testing.T) *env {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	box, err := crypto.New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	dir := t.TempDir()
	svc, err := New(st, box, filepath.Join(dir, "dumps"))
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, st: st, box: box, svc: svc, dir: dir, ctx: context.Background()}
}

// sqliteDB creates a SQLite file with the schema and registers it as a monitored database.
func (e *env) sqliteDB(name string, withSchema bool, importable bool) (id, path string) {
	e.t.Helper()
	path = filepath.Join(e.dir, name+".db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer db.Close()
	if withSchema {
		if _, err := db.Exec(schemaSQL); err != nil {
			e.t.Fatal(err)
		}
	}
	enc, _ := e.box.Encrypt(path)
	id, err = e.st.CreateMonitoredDatabase(e.ctx, store.MonitoredDatabase{Name: name, EngineType: "sqlite", ConnectionStringEncrypted: enc, IsActive: false})
	if err != nil {
		e.t.Fatal(err)
	}
	if importable {
		if err := e.st.SetImportConnection(e.ctx, id, enc); err != nil {
			e.t.Fatal(err)
		}
	}
	return id, path
}

func seed(t *testing.T, path string, clients, loans int) {
	t.Helper()
	db, _ := sql.Open("sqlite", path)
	defer db.Close()
	tx, _ := db.Begin()
	for i := 1; i <= clients; i++ {
		var score any = float64(i) / 3
		if i%7 == 0 {
			score = nil
		}
		name := fmt.Sprintf("Zoë \"%d\"\nline2 日本", i)
		if _, err := tx.Exec(`insert into clients values (?,?,?,?)`, i, name, []byte{0, byte(i), 255}, score); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= loans; i++ {
		if _, err := tx.Exec(`insert into loans values (?,?,?,?)`, i, 1+i%clients, float64(i)*1.25, "2026-01-02T03:04:05Z"); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		tx.Exec(`insert into audit_trail values (?,?)`, fmt.Sprintf("t%d", i), "m")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// snapshot returns every table's rows as comparable strings.
func snapshot(t *testing.T, path string) map[string]string {
	t.Helper()
	db, _ := sql.Open("sqlite", path)
	defer db.Close()
	out := map[string]string{}
	for _, tbl := range []string{"clients", "loans", "audit_trail"} {
		rows, err := db.Query(`select * from ` + tbl + ` order by 1,2`)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		var sb strings.Builder
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			rows.Scan(ptrs...)
			sb.WriteString(fmt.Sprintf("%#v\n", vals))
		}
		rows.Close()
		out[tbl] = sb.String()
	}
	return out
}

func (e *env) wait(jobID string) *store.DumpJob {
	e.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		j, _ := e.st.GetDumpJob(e.ctx, jobID)
		if j != nil && j.Status != store.DumpQueued && j.Status != store.DumpRunning {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	j, _ := e.st.GetDumpJob(e.ctx, jobID)
	e.t.Fatalf("job %s did not finish (status %s, %d/%d tables, %d rows, current %q)\n%s", jobID, j.Status, j.TablesDone, j.TablesTotal, j.RowsDone, j.CurrentTable, logsOf(e, jobID))
	return nil
}

func (e *env) export(dbID string) *store.DumpJob {
	e.t.Helper()
	id, err := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: dbID, CreatedBy: "test"})
	if err != nil {
		e.t.Fatal(err)
	}
	j := e.wait(id)
	if j.Status != store.DumpSucceeded {
		e.t.Fatalf("export %s: %s", j.Status, j.Error)
	}
	return j
}

func (e *env) importInto(target string, src *store.DumpJob, opts ImportOptions) *store.DumpJob {
	e.t.Helper()
	id, err := e.svc.StartImport(e.ctx, ImportRequest{TargetDatabaseID: target, SourceJobID: src.ID, Options: opts, CreatedBy: "test"})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.wait(id)
}

func logsOf(e *env, jobID string) string {
	ls, _ := e.st.ListDumpLogs(e.ctx, jobID, 0, 5000)
	var sb strings.Builder
	for _, l := range ls {
		sb.WriteString(l.Level + ": " + l.Message + "\n")
	}
	return sb.String()
}

func TestExportImportRoundTrip(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 5000, 3000) // > exportPageSize so keyset paging is exercised
	dstID, dstPath := e.sqliteDB("dst", true, true)

	exp := e.export(srcID)
	if exp.TablesTotal != 3 || exp.RowsDone != 5000+3000+10 {
		t.Fatalf("progress: tables=%d rows=%d", exp.TablesTotal, exp.RowsDone)
	}
	if !strings.Contains(logsOf(e, exp.ID), "audit_trail has no primary key") {
		t.Fatalf("expected a no-PK warning in the logs:\n%s", logsOf(e, exp.ID))
	}

	// at rest the dump is ciphertext
	raw, err := os.ReadFile(e.svc.filePath(exp.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("Zoë")) || bytes.Contains(raw, []byte("clients")) || bytes.Contains(raw, []byte(`"t":"row"`)) {
		t.Fatal("dump file is not encrypted")
	}
	if st, _ := os.Stat(e.svc.filePath(exp.FileName)); st.Mode().Perm() != 0o600 {
		t.Fatalf("dump file mode %v", st.Mode().Perm())
	}

	// pre-existing junk in the target must disappear in replace mode
	db, _ := sql.Open("sqlite", dstPath)
	db.Exec(`insert into clients values (999999,'junk',null,null)`)
	db.Close()
	before := snapshot(t, dstPath)

	dry := e.importInto(dstID, exp, ImportOptions{Mode: ModeReplace, DryRun: true})
	if dry.Status != store.DumpSucceeded || !strings.Contains(logsOf(e, dry.ID), "dry run OK") {
		t.Fatalf("dry run: %s %s\n%s", dry.Status, dry.Error, logsOf(e, dry.ID))
	}
	if fmt.Sprint(snapshot(t, dstPath)) != fmt.Sprint(before) {
		t.Fatal("dry run modified the target")
	}

	imp := e.importInto(dstID, exp, ImportOptions{Mode: ModeReplace})
	if imp.Status != store.DumpSucceeded {
		t.Fatalf("import: %s %s\n%s", imp.Status, imp.Error, logsOf(e, imp.ID))
	}
	if got, want := snapshot(t, dstPath), snapshot(t, srcPath); fmt.Sprint(got) != fmt.Sprint(want) {
		for k := range want {
			if got[k] != want[k] {
				t.Fatalf("table %s differs after round trip (got %d bytes, want %d)", k, len(got[k]), len(want[k]))
			}
		}
	}

	// append mode adds rows on top of what is there
	app := e.importInto(dstID, exp, ImportOptions{Mode: ModeAppend, Tables: []string{"audit_trail"}})
	if app.Status != store.DumpSucceeded {
		t.Fatalf("append: %s %s", app.Status, app.Error)
	}
	db, _ = sql.Open("sqlite", dstPath)
	var n int
	db.QueryRow(`select count(*) from audit_trail`).Scan(&n)
	db.Close()
	if n != 20 {
		t.Fatalf("audit_trail rows after append = %d, want 20", n)
	}
}

func TestImportIsAtomic(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 50, 50)
	exp := e.export(srcID)

	dstID, dstPath := e.sqliteDB("dst", false, true)
	db, _ := sql.Open("sqlite", dstPath)
	// loans rejects big amounts: the import fails on the SECOND table, after clients were already loaded
	db.Exec(`create table clients(id integer primary key, name text not null, photo blob, score real);
	         create table loans(id integer primary key, client_id integer not null references clients(id), amount numeric check (amount < 30), opened text);
	         create table audit_trail(ts text, msg text);
	         insert into clients values (777,'keep me',null,null);`)
	db.Close()
	before := snapshot(t, dstPath)

	imp := e.importInto(dstID, exp, ImportOptions{Mode: ModeReplace})
	if imp.Status != store.DumpFailed || !strings.Contains(imp.Error, "CHECK") {
		t.Fatalf("expected failure on the CHECK constraint, got %s %q", imp.Status, imp.Error)
	}
	if got := snapshot(t, dstPath); fmt.Sprint(got) != fmt.Sprint(before) {
		t.Fatalf("failed import left the target changed:\nbefore %v\nafter  %v", before["clients"][:80], got["clients"][:80])
	}
}

func TestDryRunReportsSchemaProblemsAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 5, 5)
	exp := e.export(srcID)

	dstID, dstPath := e.sqliteDB("dst", false, true)
	db, _ := sql.Open("sqlite", dstPath)
	db.Exec(`create table clients(id integer primary key, name text not null);  -- missing photo, score
	         create table loans(id integer primary key, client_id integer, amount numeric, opened text);`) // no audit_trail
	db.Close()

	j := e.importInto(dstID, exp, ImportOptions{Mode: ModeReplace, DryRun: true})
	logs := logsOf(e, j.ID)
	if j.Status != store.DumpFailed {
		t.Fatalf("expected the dry run to fail, got %s", j.Status)
	}
	for _, want := range []string{`column "photo" does not exist`, `column "score" does not exist`, "audit_trail: no such table in the target"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in:\n%s", want, logs)
		}
	}

	// With the missing table tolerated the table is skipped with a warning, but the column problems remain fatal.
	j = e.importInto(dstID, exp, ImportOptions{Mode: ModeAppend, DryRun: true, SkipMissingTables: true})
	if j.Status != store.DumpFailed || strings.Contains(logsOf(e, j.ID), "audit_trail: no such table in the target (import") {
		t.Fatalf("skip-missing: %s\n%s", j.Status, logsOf(e, j.ID))
	}
}

func TestCrossNamingMatchesUnqualifiedTable(t *testing.T) {
	// a dump from an engine that qualifies names ("public.x") loads into one that does not ("x")
	plan := []*planTable{{name: "public.clients", cols: nil}, {name: "app.nope"}}
	meta := mustMeta("clients", "id", "name")
	probs := matchPlan(plan, meta, nil, true, false)
	if plan[0].skip || plan[0].target != "clients" {
		t.Fatalf("plan[0] = %+v", plan[0])
	}
	if !plan[1].skip {
		t.Fatal("unknown table should be skipped when skipMissing is set")
	}
	_ = probs
}

func TestCorruptDumpIsRejectedBeforeAnyWrite(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 30, 30)
	exp := e.export(srcID)
	dstID, dstPath := e.sqliteDB("dst", true, true)
	before := snapshot(t, dstPath)

	path := e.svc.filePath(exp.FileName)
	raw, _ := os.ReadFile(path)

	for name, bad := range map[string][]byte{
		"truncated":   raw[:len(raw)-40],
		"bit flipped": func() []byte { b := append([]byte(nil), raw...); b[len(b)/2] ^= 0x40; return b }(),
	} {
		os.WriteFile(path, bad, 0o600)
		j := e.importInto(dstID, exp, ImportOptions{Mode: ModeReplace})
		if j.Status != store.DumpFailed || !strings.Contains(j.Error, "verification failed") {
			t.Fatalf("%s: status=%s err=%q", name, j.Status, j.Error)
		}
		if fmt.Sprint(snapshot(t, dstPath)) != fmt.Sprint(before) {
			t.Fatalf("%s: target changed", name)
		}
	}
}

func TestCancelExport(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 20, 20)
	db, _ := sql.Open("sqlite", srcPath)
	tx, _ := db.Begin()
	for i := 0; i < 200000; i++ {
		tx.Exec(`insert into audit_trail values (?, 'filler filler filler filler')`, i)
	}
	tx.Commit()
	db.Close()

	id, err := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: srcID})
	if err != nil {
		t.Fatal(err)
	}
	// wait until it is genuinely mid-flight
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		j, _ := e.st.GetDumpJob(e.ctx, id)
		if j.Status == store.DumpRunning {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !e.svc.Cancel(id) {
		t.Skip("job finished before it could be cancelled")
	}
	j := e.wait(id)
	if j.Status != store.DumpCancelled {
		t.Fatalf("status %s (err %q)", j.Status, j.Error)
	}
	left, _ := filepath.Glob(filepath.Join(e.svc.dir, "*"))
	if len(left) != 0 {
		t.Fatalf("cancelled export left files behind: %v", left)
	}
}

func TestImportGating(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 3, 3)
	exp := e.export(srcID)

	// no write connection configured → refused, with the dedicated error
	noImport, _ := e.sqliteDB("noimport", true, false)
	_, err := e.svc.StartImport(e.ctx, ImportRequest{TargetDatabaseID: noImport, SourceJobID: exp.ID, Options: ImportOptions{Mode: ModeReplace}})
	if !errors.Is(err, ErrImportDisabled) {
		t.Fatalf("got %v", err)
	}

	// an engine without a writer is refused by the registry (every engine the store allows has one now)
	if registry.CanImport("db2") {
		t.Fatal("db2 reported as importable")
	}
	if _, err := registry.NewWriter("db2", "x"); err == nil {
		t.Fatal("a writer was built for an unknown engine")
	}
	for _, eng := range []string{"sqlite", "postgres", "mysql", "mariadb", "mssql", "oracle"} {
		if !registry.CanImport(eng) {
			t.Fatalf("%s should be importable", eng)
		}
	}

	// bad mode, missing source
	ok, _ := e.sqliteDB("ok", true, true)
	if _, err := e.svc.StartImport(e.ctx, ImportRequest{TargetDatabaseID: ok, SourceJobID: exp.ID, Options: ImportOptions{Mode: "overwrite"}}); err == nil {
		t.Fatal("bad mode accepted")
	}
	if _, err := e.svc.StartImport(e.ctx, ImportRequest{TargetDatabaseID: ok, SourceJobID: "nope", Options: ImportOptions{Mode: ModeAppend}}); err == nil {
		t.Fatal("missing source accepted")
	}
	// an import job is not a valid source
	imp := e.importInto(ok, exp, ImportOptions{Mode: ModeAppend})
	if _, err := e.svc.StartImport(e.ctx, ImportRequest{TargetDatabaseID: ok, SourceJobID: imp.ID, Options: ImportOptions{Mode: ModeAppend}}); err == nil {
		t.Fatal("an import job was accepted as a source")
	}
}

func TestDownloadAndUploadAcrossInstances(t *testing.T) {
	a := newEnv(t)
	srcID, srcPath := a.sqliteDB("src", true, false)
	seed(t, srcPath, 40, 40)
	exp := a.export(srcID)

	rc, _, err := a.svc.OpenDownload(a.ctx, exp.ID)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := io.ReadAll(rc)
	rc.Close()
	if len(plain) < 2 || plain[0] != 0x1f || plain[1] != 0x8b {
		t.Fatal("download is not the plain gzip dump")
	}

	// a different instance (different master key) accepts it and re-encrypts with its own key
	b := newEnv(t)
	upID, err := b.svc.Upload(b.ctx, bytes.NewReader(plain), "tester")
	if err != nil {
		t.Fatal(err)
	}
	dstID, dstPath := b.sqliteDB("dst", true, true)
	up, _ := b.st.GetDumpJob(b.ctx, upID)
	if up.Kind != store.DumpKindUpload || up.DatabaseName != "src" {
		t.Fatalf("upload job: %+v", up)
	}
	imp := b.importInto(dstID, up, ImportOptions{Mode: ModeReplace})
	if imp.Status != store.DumpSucceeded {
		t.Fatalf("import of uploaded dump: %s %s", imp.Status, imp.Error)
	}
	if fmt.Sprint(snapshot(t, dstPath)) != fmt.Sprint(snapshot(t, srcPath)) {
		t.Fatal("data differs after cross-instance transfer")
	}

	// garbage and truncated uploads are rejected and leave nothing behind
	for name, data := range map[string][]byte{"garbage": []byte("hello world"), "truncated": plain[:len(plain)-20]} {
		before, _ := filepath.Glob(filepath.Join(b.svc.dir, "*"))
		if _, err := b.svc.Upload(b.ctx, bytes.NewReader(data), "tester"); err == nil {
			t.Fatalf("%s upload accepted", name)
		}
		after, _ := filepath.Glob(filepath.Join(b.svc.dir, "*"))
		if len(after) != len(before) {
			t.Fatalf("%s upload left files: %v", name, after)
		}
	}
}

func TestOrderParentsFirst(t *testing.T) {
	meta := mustMeta("a_child", "id")
	meta = append(meta, mustMeta("z_parent", "id")...)
	meta = append(meta, mustMeta("m_cycle1", "id")...)
	meta = append(meta, mustMeta("m_cycle2", "id")...)
	fks := []fk{{"a_child", "z_parent"}, {"m_cycle1", "m_cycle2"}, {"m_cycle2", "m_cycle1"}}
	out := orderParentsFirst(meta, toFKs(fks))
	pos := map[string]int{}
	for i, t := range out {
		pos[t.QualifiedName()] = i
	}
	if pos["z_parent"] > pos["a_child"] {
		t.Fatalf("parent must precede child: %v", pos)
	}
	if len(out) != 4 {
		t.Fatalf("tables lost: %v", pos)
	}
}

func TestInterruptedJobsAreFailedOnStartup(t *testing.T) {
	e := newEnv(t)
	id, _ := e.st.CreateDumpJob(e.ctx, store.DumpJob{Kind: store.DumpKindExport, Status: store.DumpRunning})
	os.WriteFile(filepath.Join(e.svc.dir, "x.fdump.part"), []byte("partial customer data"), 0o600)
	svc2, err := New(e.st, e.box, e.svc.dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = svc2
	j, _ := e.st.GetDumpJob(e.ctx, id)
	if j.Status != store.DumpFailed || !strings.Contains(j.Error, "restart") {
		t.Fatalf("job: %+v", j)
	}
	if _, err := os.Stat(filepath.Join(e.svc.dir, "x.fdump.part")); !os.IsNotExist(err) {
		t.Fatal("stale partial file was kept")
	}
}

func TestBrokerDropsSlowSubscriberWithoutBlocking(t *testing.T) {
	b := NewBroker()
	ch, unsub := b.Subscribe("j")
	defer unsub()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ { // far beyond the 256 buffer, with nobody reading
			b.Publish("j", Event{Type: "log"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on a slow subscriber")
	}
	n := 0
	for range ch { // channel must be closed so the client knows to reconnect
		n++
	}
	if n != 256 {
		t.Fatalf("drained %d events", n)
	}
}

func TestTwoDumpTablesCannotShareOneTarget(t *testing.T) {
	// a dump spanning two source schemas with the same table name must not be
	// loaded into one target table: the dry run has to say so before any write
	plan := []*planTable{{name: "FINDIFF.TBL_LOANS"}, {name: "FINDIFF_STG.TBL_LOANS"}}
	meta := mustMeta("TBL_LOANS", "LOAN_ID")
	probs := matchPlan(plan, meta, nil, false, false)
	var errs []string
	for _, p := range probs {
		if p.level == "error" {
			errs = append(errs, p.msg)
		}
	}
	if len(errs) != 1 || !strings.Contains(errs[0], "both be loaded into") {
		t.Fatalf("want one duplicate-target error, got %v", probs)
	}
}

func tableNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	db, _ := sql.Open("sqlite", path)
	defer db.Close()
	rows, err := db.Query(`select name from sqlite_master where type in ('table','index') and name not like 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		rows.Scan(&n)
		out[n] = true
	}
	return out
}

func TestCreateMissingBuildsTheSchemaThenLoads(t *testing.T) {
	e := newEnv(t)
	src, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 40, 120)
	sdb, _ := sql.Open("sqlite", srcPath)
	if _, err := sdb.Exec(`create index ix_loans_client on loans(client_id)`); err != nil {
		t.Fatal(err)
	}
	sdb.Close()
	dst, dstPath := e.sqliteDB("dst", false, true)

	exp := e.export(src)
	// without the option the missing tables are still an error, as before
	if j := e.importInto(dst, exp, ImportOptions{Mode: ModeAppend}); j.Status != store.DumpFailed {
		t.Fatalf("import without create_missing should fail on missing tables, got %s", j.Status)
	}

	j := e.importInto(dst, exp, ImportOptions{Mode: ModeAppend, CreateMissing: true})
	if j.Status != store.DumpSucceeded {
		t.Fatalf("import with create_missing: %s %s\n%s", j.Status, j.Error, logsOf(e, j.ID))
	}
	if !reflect.DeepEqual(snapshot(t, srcPath), snapshot(t, dstPath)) {
		t.Fatal("data differs after creating the tables and loading")
	}
	names := tableNames(t, dstPath)
	for _, want := range []string{"clients", "loans", "audit_trail", "ix_loans_client"} {
		if !names[want] {
			t.Errorf("target is missing %s; has %v", want, names)
		}
	}
	// the foreign key came across with the table
	ddb, _ := sql.Open("sqlite", dstPath)
	defer ddb.Close()
	var fkCount int
	if err := ddb.QueryRow(`select count(*) from pragma_foreign_key_list('loans')`).Scan(&fkCount); err != nil || fkCount != 1 {
		t.Errorf("loans should keep its foreign key, got %d (%v)", fkCount, err)
	}
	// and it is idempotent in effect: a second run finds the tables and just appends
	if j2 := e.importInto(dst, exp, ImportOptions{Mode: ModeReplace, CreateMissing: true}); j2.Status != store.DumpSucceeded {
		t.Fatalf("second import (replace): %s %s\n%s", j2.Status, j2.Error, logsOf(e, j2.ID))
	}
	if !reflect.DeepEqual(snapshot(t, srcPath), snapshot(t, dstPath)) {
		t.Fatal("data differs after the second import")
	}
}

func TestDryRunWithCreateMissingChangesNothing(t *testing.T) {
	e := newEnv(t)
	src, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 10, 20)
	dst, dstPath := e.sqliteDB("dst", false, true)
	exp := e.export(src)
	j := e.importInto(dst, exp, ImportOptions{Mode: ModeAppend, DryRun: true, CreateMissing: true})
	if j.Status != store.DumpSucceeded {
		t.Fatalf("dry run: %s %s\n%s", j.Status, j.Error, logsOf(e, j.ID))
	}
	if !strings.Contains(logsOf(e, j.ID), "would be loaded") || !strings.Contains(logsOf(e, j.ID), "created first") {
		t.Errorf("the dry run should say tables would be created:\n%s", logsOf(e, j.ID))
	}
	if n := tableNames(t, dstPath); len(n) != 0 {
		t.Errorf("a dry run must not create anything, found %v", n)
	}
}

func TestFailedLoadLeavesNoCreatedTables(t *testing.T) {
	e := newEnv(t)
	src, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 10, 20)
	// the target already has the parent table with a clashing key, so the load fails
	// after the missing tables were created inside the transaction
	dst, dstPath := e.sqliteDB("dst", false, true)
	ddb, _ := sql.Open("sqlite", dstPath)
	if _, err := ddb.Exec(`create table clients(id integer primary key, name text not null, photo blob, score real); insert into clients values (1, 'x', null, null)`); err != nil {
		t.Fatal(err)
	}
	ddb.Close()
	exp := e.export(src)
	j := e.importInto(dst, exp, ImportOptions{Mode: ModeAppend, CreateMissing: true})
	if j.Status != store.DumpFailed {
		t.Fatalf("expected the load to fail on the duplicate key, got %s\n%s", j.Status, logsOf(e, j.ID))
	}
	names := tableNames(t, dstPath)
	if names["loans"] || names["audit_trail"] {
		t.Errorf("tables created by the failed import must be rolled back, found %v", names)
	}
}
