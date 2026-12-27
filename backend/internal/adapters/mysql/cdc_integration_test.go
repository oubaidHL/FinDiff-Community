// SPDX-License-Identifier: AGPL-3.0-only

package mysql

// Needs MySQL with the binary log on (the default of MySQL 8). Skipped unless set:
//
//	FINDIFF_TEST_MYSQL_SRC   e.g. root:myroot@tcp(localhost:53306)/src

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

type binEnv struct {
	t   *testing.T
	dsn string
	db  *sql.DB
	a   *Adapter
	ctx context.Context
}

func newBinEnv(t *testing.T) *binEnv {
	t.Helper()
	dsn := os.Getenv("FINDIFF_TEST_MYSQL_SRC")
	if dsn == "" {
		t.Skip("FINDIFF_TEST_MYSQL_SRC not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	e := &binEnv{t: t, dsn: dsn, db: db, a: a, ctx: context.Background()}
	for _, tbl := range []string{"cdc_loans", "cdc_codes", "cdc_pairs", "cdc_unsigned", "cdc_other", "cdc_bad"} {
		e.exec("drop table if exists " + tbl)
	}
	e.exec("create table cdc_loans(id int primary key, client varchar(50), amount decimal(12,2))")
	e.exec("create table cdc_codes(code varchar(20) primary key, v int)")
	e.exec("create table cdc_pairs(a int, b varchar(30), v varchar(10), primary key (a, b))")
	e.exec("create table cdc_unsigned(id bigint unsigned primary key, small tinyint unsigned, v int)")
	e.exec("create table cdc_other(id int primary key, v int)")
	e.exec("create table cdc_bad(ts datetime primary key, v int)")
	return e
}

func (e *binEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Exec(q, args...); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
}

func (e *binEnv) version() int64 {
	e.t.Helper()
	v, err := e.a.CurrentChangeVersion(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *binEnv) changed(since int64, table string, pk ...string) ([]adapters.ChangedRow, int64, error) {
	a, err := New(e.dsn)
	if err != nil {
		e.t.Fatal(err)
	}
	defer a.Close()
	schema := e.schema()
	return a.FetchRowsChangedSinceVersion(e.ctx, schema+"."+table, pk, since)
}

func (e *binEnv) schema() string {
	var s string
	if err := e.db.QueryRow("select database()").Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func keysOf(rows []adapters.ChangedRow, pk string) (present, deleted []string) {
	for _, r := range rows {
		k := common.Normalize(r.PrimaryKey[pk])
		if r.Deleted {
			deleted = append(deleted, k)
		} else {
			present = append(present, k)
		}
	}
	sort.Strings(present)
	sort.Strings(deleted)
	return
}

func eq(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

func TestBinlogReportsInsertUpdateDeleteAndNetEffect(t *testing.T) {
	e := newBinEnv(t)
	since := e.version()
	e.exec("insert into cdc_loans values (1,'a',10),(2,'b',20),(3,'c',30),(4,'d',40),(5,'e',50)")
	e.exec("update cdc_loans set amount = 11 where id = 1")
	e.exec("update cdc_loans set amount = 12 where id = 1")
	e.exec("delete from cdc_loans where id = 2")
	e.exec("delete from cdc_loans where id = 3")
	e.exec("insert into cdc_loans values (3,'c-again',33)")
	e.exec("insert into cdc_loans values (9,'tmp',1)")
	e.exec("delete from cdc_loans where id = 9")
	e.exec("insert into cdc_other values (1, 1)") // another table's change must not appear

	rows, v, err := e.changed(since, "cdc_loans", "id")
	if err != nil {
		t.Fatal(err)
	}
	present, deleted := keysOf(rows, "id")
	if !eq(present, []string{"1", "3", "4", "5"}) || !eq(deleted, []string{"2", "9"}) {
		t.Fatalf("present=%v deleted=%v", present, deleted)
	}
	if v <= since {
		t.Fatalf("the version did not advance: %d <= %d", v, since)
	}
	for _, r := range rows {
		if r.Deleted {
			if r.Data != nil {
				t.Fatalf("a delete carries data: %+v", r)
			}
			continue
		}
		id := common.Normalize(r.PrimaryKey["id"])
		if id == "1" && common.Normalize(r.Data["amount"]) != "12.00" {
			t.Fatalf("row 1 is not the CURRENT content: %v", r.Data)
		}
		if id == "3" && common.Normalize(r.Data["client"]) != "c-again" {
			t.Fatalf("row 3: %v", r.Data)
		}
	}
	// nothing new since: no rows, same version, and no connection needed to find that out
	if rows, v2, err := e.changed(v, "cdc_loans", "id"); err != nil || len(rows) != 0 || v2 != v {
		t.Fatalf("idle read: %d rows, version %d->%d, %v", len(rows), v, v2, err)
	}
	// the other table sees only its own change
	if rows, _, _ := e.changed(since, "cdc_other", "id"); len(rows) != 1 {
		t.Fatalf("cdc_other got %d rows", len(rows))
	}
}

func TestBinlogPrimaryKeyChangeAndKeyTypes(t *testing.T) {
	e := newBinEnv(t)
	e.exec("insert into cdc_loans values (1,'a',10)")
	since := e.version()
	e.exec("update cdc_loans set id = 100 where id = 1")
	rows, _, err := e.changed(since, "cdc_loans", "id")
	if err != nil {
		t.Fatal(err)
	}
	present, deleted := keysOf(rows, "id")
	if !eq(present, []string{"100"}) || !eq(deleted, []string{"1"}) {
		t.Fatalf("a key change must delete the old key and add the new: present=%v deleted=%v", present, deleted)
	}

	// string keys, including characters that are special in SQL and in other formats
	since = e.version()
	e.exec(`insert into cdc_codes values ('A-1', 1), ('it''s: [x]', 2), ('zz', 3)`)
	e.exec(`update cdc_codes set v = 9 where code = 'A-1'`)
	e.exec(`delete from cdc_codes where code = 'zz'`)
	rows, _, err = e.changed(since, "cdc_codes", "code")
	if err != nil {
		t.Fatal(err)
	}
	present, deleted = keysOf(rows, "code")
	if !eq(present, []string{"A-1", "it's: [x]"}) || !eq(deleted, []string{"zz"}) {
		t.Fatalf("string keys: present=%v deleted=%v", present, deleted)
	}

	// composite key
	since = e.version()
	e.exec(`insert into cdc_pairs values (1,'x','v1'),(2,'y','v2')`)
	e.exec(`update cdc_pairs set v = 'v1b' where a = 1`)
	e.exec(`delete from cdc_pairs where a = 2`)
	rows, _, err = e.changed(since, "cdc_pairs", "a", "b")
	if err != nil || len(rows) != 2 {
		t.Fatalf("composite: %d rows, %v", len(rows), err)
	}
	for _, r := range rows {
		a := common.Normalize(r.PrimaryKey["a"])
		if !(a == "1" && !r.Deleted && common.Normalize(r.Data["v"]) == "v1b") && !(a == "2" && r.Deleted && common.Normalize(r.PrimaryKey["b"]) == "y") {
			t.Fatalf("unexpected %+v", r)
		}
	}

	// unsigned keys arrive as signed numbers from the client and must come back exact
	since = e.version()
	e.exec(`insert into cdc_unsigned values (18446744073709551615, 255, 1), (9007199254740993, 200, 2)`)
	e.exec(`delete from cdc_unsigned where v = 2`)
	rows, _, err = e.changed(since, "cdc_unsigned", "id")
	if err != nil {
		t.Fatal(err)
	}
	present, deleted = keysOf(rows, "id")
	if !eq(present, []string{"18446744073709551615"}) || !eq(deleted, []string{"9007199254740993"}) {
		t.Fatalf("unsigned keys: present=%v deleted=%v", present, deleted)
	}
}

func TestBinlogRefusesWhatItCannotDoSafely(t *testing.T) {
	e := newBinEnv(t)
	expired := func(err error, why string) {
		t.Helper()
		if !errors.Is(err, adapters.ErrChangeTrackingVersionExpired) || (why != "" && !strings.Contains(err.Error(), why)) {
			t.Fatalf("want a fallback error mentioning %q, got %v", why, err)
		}
	}

	// a key type the feed cannot map exactly
	since := e.version()
	e.exec("insert into cdc_bad values ('2026-01-01 00:00:00', 1)")
	_, _, err := e.changed(since, "cdc_bad", "ts")
	expired(err, "not supported")

	// DDL on the table inside the window
	since = e.version()
	e.exec("insert into cdc_loans values (50,'x',1)")
	e.exec("alter table cdc_loans add column note varchar(10)")
	_, _, err = e.changed(since, "cdc_loans", "id")
	// refused either by the column count already differing or by the ALTER statement itself
	if err == nil || !errors.Is(err, adapters.ErrChangeTrackingVersionExpired) || !(strings.Contains(err.Error(), "statement") || strings.Contains(err.Error(), "column count")) {
		t.Fatalf("DDL in the window was not refused: %v", err)
	}
	e.exec("alter table cdc_loans drop column note")

	// TRUNCATE is DDL in MySQL: every row is gone with no per-row record
	since = e.version()
	e.exec("truncate table cdc_other")
	_, _, err = e.changed(since, "cdc_other", "id")
	expired(err, "statement")

	// statement-based logging of a write cannot be read row by row
	since = e.version()
	conn, cerr := e.db.Conn(e.ctx)
	if cerr != nil {
		t.Fatal(cerr)
	}
	if _, cerr = conn.ExecContext(e.ctx, "SET SESSION binlog_format = 'STATEMENT'"); cerr == nil {
		if _, cerr = conn.ExecContext(e.ctx, "insert into cdc_loans values (60,'stmt',1)"); cerr != nil {
			t.Fatal(cerr)
		}
		conn.ExecContext(e.ctx, "SET SESSION binlog_format = 'ROW'")
		_, _, err = e.changed(since, "cdc_loans", "id")
		expired(err, "statement")
	} else {
		t.Logf("cannot switch the session to statement logging here: %v", cerr)
	}
	conn.Close()

	// nothing earlier to read from
	if _, _, err := e.changed(0, "cdc_loans", "id"); err != nil {
		expired(err, "no earlier position")
	} else {
		t.Fatal("version 0 was accepted")
	}

	// a position the server no longer has (purged log files). Use the start of the OLDEST file,
	// which the purge is certain to remove (a server may keep some newer files it is still using).
	e.exec("flush binary logs")
	e.exec("flush binary logs")
	names := e.binlogFiles()
	stale, verr := encodeVersion(names[0], 4)
	if verr != nil {
		t.Fatal(verr)
	}
	e.exec("purge binary logs to '" + names[len(names)-1] + "'")
	if after := e.binlogFiles(); after[0] == names[0] {
		t.Skipf("the server refused to purge %s here", names[0])
	}
	e.exec("insert into cdc_loans values (70,'after-purge',1)")
	_, _, err = e.changed(stale, "cdc_loans", "id")
	expired(err, "")
}

func (e *binEnv) binlogFiles() []string {
	e.t.Helper()
	rows, err := e.db.Query("show binary logs")
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var names []string
	for rows.Next() {
		var name string
		var size int64
		var extra sql.NullString
		if len(cols) == 3 {
			rows.Scan(&name, &size, &extra)
		} else {
			rows.Scan(&name, &size)
		}
		names = append(names, name)
	}
	return names
}

func TestSupportsChangeTracking(t *testing.T) {
	e := newBinEnv(t)
	ok, err := e.a.SupportsChangeTracking(e.ctx, e.schema()+".cdc_loans")
	if err != nil || !ok {
		t.Fatalf("an ordinary MySQL 8 server should support the feed: %v %v", ok, err)
	}
}

func TestBinlogRefusesAKeyInAnotherCharacterSet(t *testing.T) {
	e := newBinEnv(t)
	e.exec("drop table if exists cdc_latin")
	e.exec("create table cdc_latin (code varchar(20) character set latin1 primary key, n int)")
	defer e.exec("drop table cdc_latin")
	since := e.version()
	e.exec("insert into cdc_latin values ('é', 1)")
	rows, _, err := e.changed(since, "cdc_latin", "code")
	if !errors.Is(err, adapters.ErrChangeTrackingVersionExpired) {
		t.Fatalf("%+v, %v", rows, err)
	}
}
