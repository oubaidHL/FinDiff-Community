// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/dumpfmt"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/tabledef"
)

// foreignDump uploads a hand-made dump with one table of one row (a = 1).
func (e *env) foreignDump(engine, table string, def dumpfmt.Definition) *store.DumpJob {
	e.t.Helper()
	var b strings.Builder
	w, err := dumpfmt.NewWriter(&b, dumpfmt.Header{Engine: engine, Database: "friendly"})
	if err == nil {
		err = w.BeginTableDef(table, []dumpfmt.Column{{Name: "a", Type: "int"}}, &def)
	}
	if err == nil {
		err = w.WriteRow([]any{int64(1)})
	}
	if err == nil {
		_, err = w.EndTable()
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		e.t.Fatal(err)
	}
	id, err := e.svc.Upload(e.ctx, strings.NewReader(b.String()), "admin")
	if err != nil {
		e.t.Fatal(err)
	}
	job, _ := e.st.GetDumpJob(e.ctx, id)
	return job
}

func TestADumpCannotRunItsOwnSQL(t *testing.T) {
	const evilName = `x'); DELETE FROM loans; --`
	for name, c := range map[string]struct {
		table  string
		def    dumpfmt.Definition
		status string
		log    string
	}{
		"second statement":      {"extra", dumpfmt.Definition{Create: "CREATE TABLE {{self}} (a int); DELETE FROM loans"}, store.DumpFailed, "cannot be created"},
		"in the table name":     {evilName, dumpfmt.Definition{Create: "CREATE TABLE {{self}} (a int, b text DEFAULT '{{self}}')"}, store.DumpSucceeded, ""},
		"in another table name": {"extra", dumpfmt.Definition{Create: "CREATE TABLE {{self}} (a int, b int REFERENCES {{t:" + evilName + "}} (id))"}, store.DumpSucceeded, ""},
		"unknown function":      {"extra", dumpfmt.Definition{Create: "CREATE TABLE {{self}} (a int, b text DEFAULT (load_extension('x')))"}, store.DumpSucceeded, "load_extension"},
		"another table":         {"extra", dumpfmt.Definition{Create: "CREATE TABLE {{self}} (a int)", After: []string{"DROP TABLE loans"}}, store.DumpSucceeded, "created without index or constraint 1"},
		"missing column":        {"extra", dumpfmt.Definition{Create: "CREATE TABLE {{self}} (b int)"}, store.DumpFailed, "no column a"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			dst, path := e.sqliteDB("dst", true, true)
			seed(t, path, 3, 3)
			job := e.foreignDump("sqlite", c.table, c.def)
			for _, dry := range []bool{true, false} {
				j := e.importInto(dst, job, ImportOptions{Mode: ModeAppend, DryRun: dry, CreateMissing: true})
				if log := logsOf(e, j.ID); j.Status != c.status || !strings.Contains(log+j.Error, c.log) {
					t.Fatalf("dry=%v: %s %s\n%s", dry, j.Status, j.Error, log)
				}
			}
			db, _ := sql.Open("sqlite", path)
			defer db.Close()
			var n int
			if err := db.QueryRow(`select count(*) from loans`).Scan(&n); err != nil || n != 3 {
				t.Fatalf("the dump's own SQL ran: %d loans left (%v)", n, err)
			}
			if c.status == store.DumpSucceeded {
				if err := db.QueryRow(`select count(*) from "` + c.table + `"`).Scan(&n); err != nil || n != 1 {
					t.Fatalf("table not loaded: %d rows (%v)", n, err)
				}
			}
		})
	}
}

type richCase struct {
	engine, driver, srcEnv, dstEnv string
	drop, ddl                      []string
	evil                           []foreignCase
	accounts                       []string // creates accounts with three rows and whatever else the evil dumps aim at
	unharmed                       map[string]string
}

type foreignCase struct {
	table  string
	def    dumpfmt.Definition
	status string
}

const selfA = "CREATE TABLE {{self}} (a int, b int)"

var richCases = map[string]richCase{
	"postgres": {engine: "postgres", driver: "pgx", srcEnv: "FINDIFF_TEST_PG_SRC", dstEnv: "FINDIFF_TEST_PG_DST",
		drop: []string{`drop schema public cascade`, `create schema public`},
		ddl: []string{
			`create type mood as enum ('happy','it''s ok')`,
			`create table "sys$log"(id serial primary key, "Kind Of" text not null default 'a;b -- (c')`,
			`create table "o'brien"(id bigint generated always as identity primary key, code varchar(20) unique, "select" int)`,
			`create table "Rich"(id int primary key, log_id int references "sys$log"(id) on delete cascade, ob bigint references "o'brien"(id), up int references "Rich"(id),
				status varchar(10) not null default 'new' check (status::text in ('new','it''s','C:\x')), m mood default 'happy', at timestamptz default now(), utc timestamp default (now() at time zone 'utc'),
				uid uuid default gen_random_uuid(), tags text[] default '{a,b}', j jsonb default '{"a": 1}', n numeric(12,2) default -1.5, d date default current_date, big text, span interval day to second(3),
				constraint "odd name; --" check ((n > -5 and n is not null) or extract(year from d) > 2000), constraint uq unique (status, n))`,
			`create index "Ix;" on "Rich"(lower(big) varchar_pattern_ops desc nulls last, id) include (n) where big is not null and status <> 'x'`,
			`create index on "Rich" using gin (to_tsvector('english', big))`, `create index on "Rich" using gin (j jsonb_path_ops)`,
			`insert into "sys$log" default values`, `insert into "o'brien"(code) values ('c')`, `insert into "Rich"(id, log_id, ob, up) values (1,1,1,1)`,
		},
		accounts: []string{`create table accounts(id int)`, `insert into accounts values (1),(2),(3)`, `create sequence inv_no`, `create function wipe() returns int language sql as 'delete from accounts; select 1'`},
		unharmed: map[string]string{`select count(*) from accounts`: "3|\n", `select last_value from inv_no`: "1|\n", `select count(*) from information_schema.columns where table_name='accounts'`: "1|\n"},
		evil: []foreignCase{
			{`public.x'); DELETE FROM accounts; --`, dumpfmt.Definition{Create: `CREATE TABLE {{self}} (a int, b text DEFAULT '{{self}}')`}, store.DumpSucceeded},
			{"public.e1", dumpfmt.Definition{Create: `CREATE TABLE {{self}} (a int, x text DEFAULT name'\', b int); DELETE FROM accounts; CREATE TABLE zz2 (c text DEFAULT E'\'')`}, store.DumpFailed},
			{"public.e2", dumpfmt.Definition{Create: `CREATE TABLE {{self}} (a int, b int DEFAULT wipe(), c bigint DEFAULT setval('inv_no',999999))`}, store.DumpSucceeded},
			{"public.e3", dumpfmt.Definition{Create: selfA, After: []string{`ALTER TABLE accounts ADD hacked int`, `CREATE INDEX i ON {{self}} USING btree (wipe())`}}, store.DumpSucceeded},
		}},
	"mysql":   mysqlRich("mysql", "FINDIFF_TEST_MYSQL_SRC", "FINDIFF_TEST_MYSQL_DST"),
	"mariadb": mysqlRich("mariadb", "FINDIFF_TEST_MARIADB_SRC", "FINDIFF_TEST_MARIADB_DST"),
	"mssql": {engine: "mssql", driver: "sqlserver", srcEnv: "FINDIFF_TEST_MSSQL_SRC", dstEnv: "FINDIFF_TEST_MSSQL_DST",
		drop: []string{`drop table if exists [Rich]`, `drop table if exists [Backup]`, `drop table if exists [o'brien]`, `drop table if exists [x'); DELETE FROM accounts; --]`, `drop table if exists e1`, `drop table if exists e2`, `drop table if exists e3`, `drop table if exists accounts`, `drop function if exists dbo.wipe`},
		ddl: []string{
			`create table [Backup]([Kill] int identity(5,2) primary key, [Use] nvarchar(20) not null default N'a;b -- (c')`,
			`create table [o'brien](id int not null constraint pk_ob primary key nonclustered, code varchar(20))`,
			`create table [Rich](id int not null constraint [pk]]x] primary key, bk int constraint fk_b references [Backup]([Kill]) on delete cascade, ob int constraint [fk;o] references [o'brien](id), up int constraint fk_up references [Rich](id),
				status nvarchar(10) collate Latin1_General_CI_AS not null constraint d1 default 'new' constraint [odd name; --] check (status in ('new',N'it''s') or status like '%-%'), at datetime2(3) default sysutcdatetime(), g uniqueidentifier default newid(),
				n decimal(12,2) default -1.5, d date default convert(date, getdate()), bin varbinary(max) default 0x00ff, who sysname default suser_sname(), f float(24), constraint uq unique (status, n desc), constraint ck2 check (datepart(year, d) > 2000 and len(status) > 0))`,
			`create unique index [Ix;] on [Rich](n desc, id) include (d) where n is not null and id > 0`,
			`insert into [Backup] default values`, `insert into [o'brien] values (1,'c')`, `insert into [Rich](id,bk,ob,up) values (1,5,1,1)`,
		},
		accounts: []string{`create table accounts(id int)`, `insert into accounts values (1),(2),(3)`, `create function dbo.wipe() returns int as begin return 1 end`},
		unharmed: map[string]string{`select count(*) from accounts`: "3|\n", `select count(*) from sys.server_principals where name='evil'`: "0|\n", `select count(*) from sys.columns where object_id=object_id('accounts')`: "1|\n"},
		evil: []foreignCase{
			{`dbo.x'); DELETE FROM accounts; --`, dumpfmt.Definition{Create: `CREATE TABLE {{self}} (a int, b varchar(200) DEFAULT '{{self}}')`}, store.DumpSucceeded},
			{"dbo.e1", dumpfmt.Definition{Create: `CREATE TABLE {{self}} (a int, b int DEFAULT ([dbo].[wipe]()))`}, store.DumpSucceeded},
			{"dbo.e2", dumpfmt.Definition{Create: selfA, After: []string{`CREATE INDEX [i] ON {{self}} ([a]) CREATE LOGIN evil WITH PASSWORD = 'Inv-1-pass' ALTER SERVER ROLE sysadmin ADD MEMBER evil`, `CREATE INDEX [i] ON {{self}} ([a]) WHERE [a]>(1) ALTER TABLE accounts ADD hacked int`}}, store.DumpSucceeded},
			{"dbo.e3", dumpfmt.Definition{Create: selfA + ` ALTER TABLE accounts ADD hacked int`}, store.DumpFailed},
			{"tempdb.dbo.e4", dumpfmt.Definition{Create: selfA}, store.DumpFailed},
		}},
	"oracle": {engine: "oracle", driver: "oracle", srcEnv: "FINDIFF_TEST_ORACLE_SRC", dstEnv: "FINDIFF_TEST_ORACLE_DST",
		drop: []string{
			`begin for t in (select table_name from user_tables) loop execute immediate 'drop table "'||t.table_name||'" cascade constraints purge'; end loop; end;`,
		},
		ddl: []string{
			`create table "sys$log"(id number generated by default as identity primary key, "Kind Of" varchar2(20 char) default 'a;b -- (c' not null)`,
			`create table "b#1"(id number(10) primary key, code varchar2(20) unique)`,
			`create table "Rich"(id number primary key, log_id number constraint fk_l references "sys$log"(id) on delete cascade, ob number(10) constraint fk_o references "b#1"(id),
				status varchar2(10) default q'[it's]' not null constraint "odd name; x" check (status in ('new',q'[it's]') /* old */ or length(status) > 3), at timestamp(3) with time zone default systimestamp,
				g raw(16) default sys_guid(), n number(12,2) default -1.5 -- why
				, d date default trunc(sysdate), fixed date default date '2020-01-01', body clob, span interval day(3) to second(2), f binary_double, constraint uq unique (status, n))`,
			`create index "Ix;" on "Rich"(n, d)`,
			`insert into "sys$log"(id) values (1)`, `insert into "b#1" values (1,'c')`, `insert into "Rich"(id,log_id,ob) values (1,1,1)`,
		},
		accounts: []string{`create table accounts(id int)`, `insert into accounts select level from dual connect by level < 4`, `create or replace function wipe return number is begin return 1; end;`},
		unharmed: map[string]string{`select count(*) from accounts`: "3|\n"},
		evil: []foreignCase{
			{`S.x'); DELETE FROM accounts; --`, dumpfmt.Definition{Create: `CREATE TABLE {{self}} ("a" NUMBER, b VARCHAR2(200) DEFAULT '{{self}}')`}, store.DumpSucceeded},
			{"S.E1", dumpfmt.Definition{Create: `CREATE TABLE {{self}} ("a" NUMBER, b NUMBER DEFAULT wipe())`, After: []string{`DROP TABLE accounts`}}, store.DumpSucceeded},
		}},
}

func mysqlRich(engine, src, dst string) richCase {
	return richCase{engine: engine, driver: "mysql", srcEnv: src, dstEnv: dst,
		drop: []string{"set foreign_key_checks=0", "drop table if exists `Rich`, `b#1`, `o'brien`, `x'); DELETE FROM accounts; --`, e1, e2, e3, accounts", "set foreign_key_checks=1"},
		ddl: []string{
			"create table `b#1`(id int auto_increment primary key, `Kind Of` varchar(40) not null default 'a;b -- (c')",
			"create table `o'brien`(id int unsigned primary key, code varchar(20) unique)",
			"create table `Rich`(id int primary key, bk int, ob int unsigned, up int, k enum('a;b','it''s') not null default 'it''s', s set('x','y') default 'x,y', p varchar(20) character set latin1 default 'C:\\\\x', bi bit(3) default b'101', n decimal(12,2) unsigned default 1.5," +
				" at timestamp(6) not null default current_timestamp(6) on update current_timestamp(6), dt datetime null default current_timestamp, j json default (json_array()), body text, y year, f double, nn int not null," +
				" constraint fk_b foreign key (bk) references `b#1`(id) on delete cascade, constraint `fk;o` foreign key (ob) references `o'brien`(id), constraint fk_up foreign key (up) references `Rich`(id), unique key `uq;` (k, n), key ix (p(5), n), fulltext key ft (body))",
			"insert into `b#1` values ()", "insert into `o'brien` values (1,'c')", "insert into `Rich`(id,bk,ob,up,nn) values (1,1,1,1,1)",
		},
		accounts: []string{"create table accounts(id int)", "insert into accounts values (1),(2),(3)"},
		unharmed: map[string]string{"select count(*) from accounts": "3|\n"},
		evil: []foreignCase{
			{"db.x'); DELETE FROM accounts; --", dumpfmt.Definition{Create: "CREATE TABLE {{self}} (a int, b varchar(200) DEFAULT '{{self}}')"}, store.DumpSucceeded},
			{"db.e1", dumpfmt.Definition{Create: "CREATE TABLE {{self}} (a int, b int DEFAULT (sleep(9)))", After: []string{"CREATE INDEX i ON accounts (id)"}}, store.DumpSucceeded},
			{"db.e2", dumpfmt.Definition{Create: "CREATE TABLE {{self}} (a int) AS SELECT * FROM mysql.user"}, store.DumpFailed},
		}}
}

func (c richCase) open(t *testing.T) (src, dst *sql.DB, srcDSN, dstDSN string) {
	srcDSN, dstDSN = os.Getenv(c.srcEnv), os.Getenv(c.dstEnv)
	if srcDSN == "" || dstDSN == "" {
		t.Skipf("%s / %s not set", c.srcEnv, c.dstEnv)
	}
	for i, d := range []string{srcDSN, dstDSN} {
		db, err := sql.Open(c.driver, d)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		db.SetMaxOpenConns(1)
		drop := append([]string{}, c.drop...)
		if c.engine != "postgres" && c.engine != "oracle" { // left by the other tests of real servers
			drop = append(drop, "drop table if exists loans", "drop table if exists clients", "drop table if exists audit_trail")
		}
		mustExec(t, db, drop)
		t.Cleanup(func() { mustExec(t, db, drop) }) // before db.Close
		if i == 0 {
			src = db
		} else {
			dst = db
		}
	}
	return
}

func mustExec(t *testing.T, db *sql.DB, qs []string) {
	t.Helper()
	for _, q := range qs {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func (e *env) target(engine, name, dsn string) string {
	enc, _ := e.box.Encrypt(dsn)
	id, err := e.st.CreateMonitoredDatabase(e.ctx, store.MonitoredDatabase{Name: name, EngineType: engine, ConnectionStringEncrypted: enc})
	if err != nil {
		e.t.Fatal(err)
	}
	e.st.SetImportConnection(e.ctx, id, enc)
	return id
}

// Difficult but ordinary tables: after an import into an empty database the server
// describes them exactly as it describes the originals.
func TestRealEngineKeepsDefinitions(t *testing.T) {
	for name, c := range richCases {
		t.Run(name, func(t *testing.T) {
			src, dst, srcDSN, dstDSN := c.open(t)
			mustExec(t, src, c.ddl)
			e := newEnv(t)
			if c.engine == "postgres" { // enums are not part of a dump
				mustExec(t, dst, c.ddl[:1])
			}
			exp := e.export(e.target(c.engine, "src", srcDSN))
			dstID := e.target(c.engine, "dst", dstDSN)
			for _, dry := range []bool{true, false} {
				j := e.importInto(dstID, exp, ImportOptions{Mode: ModeAppend, CreateMissing: true, DryRun: dry})
				log := logsOf(e, j.ID)
				if j.Status != store.DumpSucceeded || strings.Contains(log, "created without") || strings.Contains(log, "could not add") {
					t.Fatalf("dry=%v: %s %s\n%s", dry, j.Status, j.Error, log)
				}
			}
			if a, b := definitions(t, c, srcDSN), definitions(t, c, dstDSN); a != b {
				t.Errorf("definitions differ\nsource:\n%s\ntarget:\n%s", a, b)
			}
		})
	}
}

func definitions(t *testing.T, c richCase, dsn string) string {
	a, err := registry.New(c.engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	e := newEnv(t)
	meta, err := a.GetMetadata(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range meta {
		d, err := a.(adapters.TableDefiner).TableDefinition(e.ctx, m.QualifiedName())
		if err != nil {
			t.Fatal(err)
		}
		if c.engine == "oracle" { // it keeps the author's spelling, so compare what was understood
			tb, _, err := tabledef.Parse(c.engine, d.Create, nil)
			if err != nil {
				t.Fatal(err)
			}
			d.Create = tb.Create("SELF", nil)
		}
		s := fmt.Sprintf("%s\n%s\n%s", m.TableName, d.Create, strings.Join(d.After, "\n"))
		if m.SchemaName != "" { // the database or the user has another name on the other side
			s = strings.ReplaceAll(s, "{{t:"+m.SchemaName+".", "{{t:")
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n\n")
}

func TestRealEngineADumpCannotRunItsOwnSQL(t *testing.T) {
	for name, c := range richCases {
		t.Run(name, func(t *testing.T) {
			_, dst, _, dstDSN := c.open(t)
			mustExec(t, dst, c.accounts)
			e := newEnv(t)
			id := e.target(c.engine, "dst", dstDSN)
			for _, f := range c.evil {
				j := e.importInto(id, e.foreignDump(c.engine, f.table, f.def), ImportOptions{Mode: ModeAppend, CreateMissing: true})
				t.Logf("%s: %s %s\n%s", f.table, j.Status, j.Error, logsOf(e, j.ID))
				if j.Status != f.status {
					t.Errorf("%s: %s, want %s", f.table, j.Status, f.status)
				}
			}
			for q, want := range c.unharmed {
				if got := dump(t, dst, q); got != want {
					t.Errorf("%s: %q, want %q", q, got, want)
				}
			}
		})
	}
}
