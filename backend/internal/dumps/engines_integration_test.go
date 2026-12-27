// SPDX-License-Identifier: AGPL-3.0-only

package dumps

// Round-trips real database servers. Skipped unless the DSN variables are set:
//
//	FINDIFF_TEST_PG_SRC / FINDIFF_TEST_PG_DST        e.g. postgres://postgres:pgpass@localhost:55432/src?sslmode=disable
//	FINDIFF_TEST_MYSQL_SRC / FINDIFF_TEST_MYSQL_DST  e.g. root:myroot@tcp(localhost:53306)/src
//
// The source and target must be separate, empty databases on the same engine.

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
	_ "github.com/sijms/go-ora/v2"

	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/store"
)

type engineCase struct {
	name, engine, driver string
	srcEnv, dstEnv       string
	loanInsert           string
	auditInsert          string
	srcID, dstID         string // optional: connection strings override the env vars (set below)
	ddl                  []string
	insertClient         string // one parameterised insert, with ? or $n placeholders
	bulk                 func(i int) []any
	query                map[string]string // table -> deterministic SELECT used for comparison
	nextID               string            // an ordinary insert relying on the sequence/auto-increment
	drop                 []string
}

var engineCases = []engineCase{
	{
		name: "postgres", engine: "postgres", driver: "pgx", srcEnv: "FINDIFF_TEST_PG_SRC", dstEnv: "FINDIFF_TEST_PG_DST",
		drop: []string{`drop table if exists loans, clients, audit_trail cascade`},
		ddl: []string{
			`create table clients(id serial primary key, name varchar(80) not null, active boolean not null default true, balance numeric(14,2), big bigint, born date, created timestamp, tz timestamptz, photo bytea, meta jsonb, ratio double precision, tags text)`,
			`create table loans(id serial primary key, client_id integer not null references clients(id), amount numeric(12,2), note text)`,
			`create table audit_trail(ts text, msg text)`,
		},
		loanInsert:   `insert into loans(client_id, amount, note) values ($1,$2,$3)`,
		auditInsert:  `insert into audit_trail values ($1,$2)`,
		insertClient: `insert into clients(name, active, balance, big, born, created, tz, photo, meta, ratio, tags) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		bulk: func(i int) []any {
			var bal any = fmt.Sprintf("%d.%02d", i, i%100)
			if i%11 == 0 {
				bal = nil
			}
			return []any{fmt.Sprintf("Zoë \"%d\"\nnewline 日本", i), i%2 == 0, bal, int64(9007199254740993) + int64(i), "2026-03-04", "2026-03-04 05:06:07.123456", "2026-03-04 05:06:07+02", []byte{0, byte(i), 255}, fmt.Sprintf(`{"n": %d, "tags": ["a","b"]}`, i), float64(i) / 7, nil}
		},
		query: map[string]string{
			"clients":     `select id, name, active, balance, big, born, created, tz at time zone 'UTC', encode(photo,'hex'), meta::text, ratio, tags from clients order by id`,
			"loans":       `select id, client_id, amount, note from loans order by id`,
			"audit_trail": `select ts, msg from audit_trail order by ts, msg`,
		},
		nextID: `insert into clients(name) values ('added after import') returning id`,
	},
	{
		name: "mysql", engine: "mysql", driver: "mysql", srcEnv: "FINDIFF_TEST_MYSQL_SRC", dstEnv: "FINDIFF_TEST_MYSQL_DST",
		drop: []string{`set foreign_key_checks=0`, `drop table if exists loans`, `drop table if exists clients`, `drop table if exists audit_trail`, `set foreign_key_checks=1`},
		ddl: []string{
			`create table clients(id int auto_increment primary key, name varchar(80) not null, active tinyint(1) not null default 1, balance decimal(14,2), big bigint, born date, created datetime(6), photo blob, meta json, ratio double, tags text) default charset utf8mb4`,
			`create table loans(id int auto_increment primary key, client_id int not null, amount decimal(12,2), note text, foreign key (client_id) references clients(id)) default charset utf8mb4`,
			`create table audit_trail(ts varchar(20), msg text) default charset utf8mb4`,
		},
		loanInsert:   `insert into loans(client_id, amount, note) values (?,?,?)`,
		auditInsert:  `insert into audit_trail values (?,?)`,
		insertClient: `insert into clients(name, active, balance, big, born, created, photo, meta, ratio, tags) values (?,?,?,?,?,?,?,?,?,?)`,
		bulk: func(i int) []any {
			var bal any = fmt.Sprintf("%d.%02d", i, i%100)
			if i%11 == 0 {
				bal = nil
			}
			return []any{fmt.Sprintf("Zoë \"%d\"\nnewline 日本", i), i % 2, bal, int64(9007199254740993) + int64(i), "2026-03-04", "2026-03-04 05:06:07.123456", []byte{0, byte(i), 255}, fmt.Sprintf(`{"n": %d, "tags": ["a", "b"]}`, i), float64(i) / 7, nil}
		},
		query: map[string]string{
			"clients":     `select id, name, active, balance, big, born, created, hex(photo), cast(meta as char), ratio, tags from clients order by id`,
			"loans":       `select id, client_id, amount, note from loans order by id`,
			"audit_trail": `select ts, msg from audit_trail order by ts, msg`,
		},
		nextID: `insert into clients(name) values ('added after import')`,
	},

	{
		name: "mssql", engine: "mssql", driver: "sqlserver", srcEnv: "FINDIFF_TEST_MSSQL_SRC", dstEnv: "FINDIFF_TEST_MSSQL_DST",
		drop: []string{`drop table if exists loans`, `drop table if exists clients`, `drop table if exists audit_trail`},
		ddl: []string{
			`create table clients(id int identity(1,1) primary key, name nvarchar(80) not null, active bit not null default 1, balance decimal(14,2), big bigint, born date, created datetime2(6), photo varbinary(max), meta nvarchar(max), ratio float, tags nvarchar(max))`,
			`create table loans(id int identity(1,1) primary key, client_id int not null references clients(id), amount decimal(12,2), note nvarchar(max))`,
			`create table audit_trail(ts nvarchar(20), msg nvarchar(max))`,
		},
		loanInsert:   `insert into loans(client_id, amount, note) values (@p1,@p2,@p3)`,
		auditInsert:  `insert into audit_trail values (@p1,@p2)`,
		insertClient: `insert into clients(name, active, balance, big, born, created, photo, meta, ratio, tags) values (@p1,@p2,@p3,@p4,@p5,@p6,@p7,@p8,@p9,@p10)`,
		bulk: func(i int) []any {
			var bal any = fmt.Sprintf("%d.%02d", i, i%100)
			if i%11 == 0 {
				bal = nil
			}
			return []any{fmt.Sprintf("Zoë \"%d\"\nnewline 日本", i), i%2 == 0, bal, int64(9007199254740993) + int64(i), "2026-03-04", "2026-03-04 05:06:07.123456", []byte{0, byte(i), 255}, fmt.Sprintf(`{"n": %d}`, i), float64(i) / 7, nil}
		},
		query: map[string]string{
			"clients":     `select id, name, active, balance, big, born, created, convert(varchar(max), photo, 2), meta, ratio, tags from clients order by id`,
			"loans":       `select id, client_id, amount, note from loans order by id`,
			"audit_trail": `select ts, msg from audit_trail order by ts, msg`,
		},
		nextID: `insert into clients(name) values (N'added after import')`,
	},
	{
		name: "oracle", engine: "oracle", driver: "oracle", srcEnv: "FINDIFF_TEST_ORACLE_SRC", dstEnv: "FINDIFF_TEST_ORACLE_DST",
		drop: []string{
			`begin execute immediate 'drop table loans'; exception when others then null; end;`,
			`begin execute immediate 'drop table clients'; exception when others then null; end;`,
			`begin execute immediate 'drop table audit_trail'; exception when others then null; end;`,
		},
		ddl: []string{
			`create table clients(id number generated by default as identity primary key, name varchar2(80) not null, active number(1) default 1 not null, balance number(14,2), big number(19), born date, created timestamp(6), photo blob, meta clob, ratio binary_double, tags varchar2(200))`,
			`create table loans(id number generated by default as identity primary key, client_id number not null references clients(id), amount number(12,2), note varchar2(200))`,
			`create table audit_trail(ts varchar2(20), msg varchar2(200))`,
		},
		loanInsert:   `insert into loans(client_id, amount, note) values (:1,:2,:3)`,
		auditInsert:  `insert into audit_trail values (:1,:2)`,
		insertClient: `insert into clients(name, active, balance, big, born, created, photo, meta, ratio, tags) values (:1,:2,:3,:4,:5,:6,:7,:8,:9,:10)`,
		bulk: func(i int) []any {
			var bal any = float64(i) + float64(i%100)/100
			if i%11 == 0 {
				bal = nil
			}
			active := 0
			if i%2 == 0 {
				active = 1
			}
			return []any{fmt.Sprintf("Zoë \"%d\" newline 日本", i), active, bal, int64(9007199254740993) + int64(i), time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 4, 5, 6, 7, 123456000, time.UTC), []byte{0, byte(i), 255}, fmt.Sprintf(`{"n": %d}`, i), float64(i) / 7, nil}
		},
		query: map[string]string{
			"clients":     `select id, name, active, balance, to_char(big), to_char(born,'YYYY-MM-DD'), to_char(created,'YYYY-MM-DD HH24:MI:SS.FF6'), rawtohex(dbms_lob.substr(photo,2000,1)), dbms_lob.substr(meta,4000,1), ratio, tags from clients order by id`,
			"loans":       `select id, client_id, amount, note from loans order by id`,
			"audit_trail": `select ts, msg from audit_trail order by ts, msg`,
		},
		// Oracle: identity counters are not advanced after an explicit-key load (documented), so no nextID check.
		nextID: "",
	},
}

func dump(t *testing.T, db *sql.DB, q string) string {
	t.Helper()
	rows, err := db.Query(q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var sb strings.Builder
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			sb.WriteString(fmt.Sprintf("%v|", v))
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func TestRealEngineRoundTrip(t *testing.T) {
	for _, c := range engineCases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			srcDSN, dstDSN := os.Getenv(c.srcEnv), os.Getenv(c.dstEnv)
			if srcDSN == "" || dstDSN == "" {
				t.Skipf("%s / %s not set", c.srcEnv, c.dstEnv)
			}
			src, err := sql.Open(c.driver, srcDSN)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			dst, err := sql.Open(c.driver, dstDSN)
			if err != nil {
				t.Fatal(err)
			}
			defer dst.Close()
			for _, db := range []*sql.DB{src, dst} {
				db.SetMaxOpenConns(1) // session-level SET statements below must stick
				for _, q := range c.drop {
					if _, err := db.Exec(q); err != nil {
						t.Fatalf("%s: %v", q, err)
					}
				}
				for _, q := range c.ddl {
					if _, err := db.Exec(q); err != nil {
						t.Fatalf("%s: %v", q, err)
					}
				}
			}

			const clients = 3000 // > one export page, so keyset paging runs on a real server
			for i := 1; i <= clients; i++ {
				if _, err := src.Exec(c.insertClient, c.bulk(i)...); err != nil {
					t.Fatalf("seed client %d: %v", i, err)
				}
			}
			for i := 1; i <= 2500; i++ {
				if _, err := src.Exec(c.loanInsert, 1+i%clients, fmt.Sprintf("%d.50", i), "note é"); err != nil {
					t.Fatalf("seed loan: %v", err)
				}
			}
			for i := 0; i < 5; i++ {
				if _, err := src.Exec(c.auditInsert, fmt.Sprintf("t%d", i), "m"); err != nil {
					t.Fatalf("seed audit: %v", err)
				}
			}
			// junk in the target that replace mode must remove
			if _, err := dst.Exec(c.insertClient, c.bulk(1)...); err != nil {
				t.Fatalf("seed junk: %v", err)
			}

			e := newEnv(t)
			enc := func(s string) string { x, _ := e.box.Encrypt(s); return x }
			srcID, _ := e.st.CreateMonitoredDatabase(e.ctx, store.MonitoredDatabase{Name: "src", EngineType: c.engine, ConnectionStringEncrypted: enc(srcDSN)})
			dstID, _ := e.st.CreateMonitoredDatabase(e.ctx, store.MonitoredDatabase{Name: "dst", EngineType: c.engine, ConnectionStringEncrypted: enc(dstDSN)})
			e.st.SetImportConnection(e.ctx, dstID, enc(dstDSN))

			exp := e.export(srcID)
			if exp.RowsDone != int64(clients+2500+5) || exp.TablesTotal != 3 {
				t.Fatalf("export progress: %d tables, %d rows\n%s", exp.TablesTotal, exp.RowsDone, logsOf(e, exp.ID))
			}

			dry := e.importInto(dstID, exp, ImportOptions{Mode: ModeReplace, DryRun: true})
			if dry.Status != store.DumpSucceeded {
				t.Fatalf("dry run: %s\n%s", dry.Error, logsOf(e, dry.ID))
			}
			imp := e.importInto(dstID, exp, ImportOptions{Mode: ModeReplace})
			if imp.Status != store.DumpSucceeded {
				t.Fatalf("import: %s\n%s", imp.Error, logsOf(e, imp.ID))
			}

			for table, q := range c.query {
				want, got := dump(t, src, q), dump(t, dst, q)
				if want != got {
					wl, gl := strings.Split(want, "\n"), strings.Split(got, "\n")
					for i := 0; i < len(wl) && i < len(gl); i++ {
						if wl[i] != gl[i] {
							t.Fatalf("%s differs at row %d (of %d vs %d)\nsource: %s\ntarget: %s", table, i+1, len(wl), len(gl), wl[i], gl[i])
						}
					}
					t.Fatalf("%s row count differs: %d vs %d", table, len(wl), len(gl))
				}
			}

			// explicit-key loads must not leave the sequence behind: the next ordinary insert has to work
			if c.nextID != "" {
				if _, err := dst.Exec(c.nextID); err != nil {
					t.Fatalf("insert after import failed (sequence not advanced?): %v", err)
				}
			}
		})
	}
}

// TestRealEngineCreateMissing exports a seeded database and imports it into an
// EMPTY one with create_missing: the target must end up with the same data and
// the same column types and primary keys, and a sequence that works.
func TestRealEngineCreateMissing(t *testing.T) {
	for _, c := range engineCases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			srcDSN, dstDSN := os.Getenv(c.srcEnv), os.Getenv(c.dstEnv)
			if srcDSN == "" || dstDSN == "" {
				t.Skipf("%s / %s not set", c.srcEnv, c.dstEnv)
			}
			src, err := sql.Open(c.driver, srcDSN)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			dst, err := sql.Open(c.driver, dstDSN)
			if err != nil {
				t.Fatal(err)
			}
			defer dst.Close()
			for _, db := range []*sql.DB{src, dst} {
				db.SetMaxOpenConns(1)
				for _, q := range c.drop {
					if _, err := db.Exec(q); err != nil {
						t.Fatalf("%s: %v", q, err)
					}
				}
			}
			for _, q := range c.ddl { // the source only; the target stays empty
				if _, err := src.Exec(q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			const clients = 400
			for i := 1; i <= clients; i++ {
				if _, err := src.Exec(c.insertClient, c.bulk(i)...); err != nil {
					t.Fatalf("seed client %d: %v", i, err)
				}
			}
			for i := 1; i <= 300; i++ {
				if _, err := src.Exec(c.loanInsert, 1+i%clients, fmt.Sprintf("%d.50", i), "note é"); err != nil {
					t.Fatalf("seed loan: %v", err)
				}
			}
			for i := 0; i < 5; i++ {
				if _, err := src.Exec(c.auditInsert, fmt.Sprintf("t%d", i), "m"); err != nil {
					t.Fatalf("seed audit: %v", err)
				}
			}

			e := newEnv(t)
			enc := func(s string) string { x, _ := e.box.Encrypt(s); return x }
			srcID, _ := e.st.CreateMonitoredDatabase(e.ctx, store.MonitoredDatabase{Name: "src", EngineType: c.engine, ConnectionStringEncrypted: enc(srcDSN)})
			dstID, _ := e.st.CreateMonitoredDatabase(e.ctx, store.MonitoredDatabase{Name: "dst", EngineType: c.engine, ConnectionStringEncrypted: enc(dstDSN)})
			e.st.SetImportConnection(e.ctx, dstID, enc(dstDSN))

			exp := e.export(srcID)
			if strings.Contains(logsOf(e, exp.ID), "definition could not be read") {
				t.Fatalf("a definition could not be read:\n%s", logsOf(e, exp.ID))
			}

			// without the option, the empty target is still refused
			if j := e.importInto(dstID, exp, ImportOptions{Mode: ModeAppend, DryRun: true}); j.Status != store.DumpFailed {
				t.Fatalf("a dry run without create_missing should fail on an empty target, got %s", j.Status)
			}
			dry := e.importInto(dstID, exp, ImportOptions{Mode: ModeAppend, DryRun: true, CreateMissing: true})
			if dry.Status != store.DumpSucceeded {
				t.Fatalf("dry run: %s\n%s", dry.Error, logsOf(e, dry.ID))
			}
			if n := countUserTables(t, c.engine, dst); n != 0 {
				t.Fatalf("a dry run must not create tables, target has %d", n)
			}
			imp := e.importInto(dstID, exp, ImportOptions{Mode: ModeAppend, CreateMissing: true})
			if imp.Status != store.DumpSucceeded {
				t.Fatalf("import with create_missing: %s\n%s", imp.Error, logsOf(e, imp.ID))
			}

			for table, q := range c.query {
				if want, got := dump(t, src, q), dump(t, dst, q); want != got {
					t.Fatalf("%s differs after creating the tables\nsource:\n%.600s\ntarget:\n%.600s", table, want, got)
				}
			}
			if a, b := shapeOf(t, c.engine, srcDSN), shapeOf(t, c.engine, dstDSN); a != b {
				t.Fatalf("table shapes differ\nsource:\n%s\ntarget:\n%s", a, b)
			}
			if c.engine == "oracle" { // tables the import created get their identity moved on
				c.nextID = `insert into clients(name) values ('added after import')`
			}
			if c.nextID != "" {
				if _, err := dst.Exec(c.nextID); err != nil {
					t.Fatalf("insert after import failed: %v", err)
				}
			}
			// a second run finds the tables already there and refreshes them
			if j := e.importInto(dstID, exp, ImportOptions{Mode: ModeReplace, CreateMissing: true}); j.Status != store.DumpSucceeded {
				t.Fatalf("second import (replace): %s\n%s", j.Error, logsOf(e, j.ID))
			}
		})
	}
}

func countUserTables(t *testing.T, engine string, db *sql.DB) int {
	t.Helper()
	q := map[string]string{
		"postgres": `select count(*) from pg_tables where schemaname not in ('pg_catalog','information_schema')`,
		"mysql":    `select count(*) from information_schema.tables where table_schema = database()`,
		"mssql":    `select count(*) from sys.tables`,
		"oracle":   `select count(*) from user_tables`,
	}[engine]
	var n int
	if err := db.QueryRow(q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// shapeOf lists every table's columns (type, key flag) by table and column name,
// ignoring the schema or database name, which legitimately differs.
func shapeOf(t *testing.T, engine, dsn string) string {
	t.Helper()
	a, err := registry.New(engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	meta, err := a.GetMetadata(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, tb := range meta {
		for _, c := range tb.Columns {
			lines = append(lines, fmt.Sprintf("%s.%s %s pk=%v", strings.ToLower(tb.TableName), strings.ToLower(c.ColumnName), strings.ToLower(c.DataType), c.IsPrimaryKey))
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// TestRealEngineFailedCreateIsUndone makes the load fail after the missing
// tables were created. Where DDL is transactional the tables vanish with the
// rollback; where it commits implicitly (MySQL, MariaDB, Oracle) the import must
// drop them again. Either way the target ends exactly as it started.
func TestRealEngineFailedCreateIsUndone(t *testing.T) {
	for _, c := range engineCases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			srcDSN, dstDSN := os.Getenv(c.srcEnv), os.Getenv(c.dstEnv)
			if srcDSN == "" || dstDSN == "" {
				t.Skipf("%s / %s not set", c.srcEnv, c.dstEnv)
			}
			src, _ := sql.Open(c.driver, srcDSN)
			defer src.Close()
			dst, _ := sql.Open(c.driver, dstDSN)
			defer dst.Close()
			for _, db := range []*sql.DB{src, dst} {
				db.SetMaxOpenConns(1)
				for _, q := range c.drop {
					if _, err := db.Exec(q); err != nil {
						t.Fatalf("%s: %v", q, err)
					}
				}
			}
			for _, q := range c.ddl {
				if _, err := src.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			for i := 1; i <= 20; i++ {
				if _, err := src.Exec(c.insertClient, c.bulk(i)...); err != nil {
					t.Fatal(err)
				}
			}
			for i := 1; i <= 10; i++ {
				if _, err := src.Exec(c.loanInsert, 1+i%20, "1.50", "n"); err != nil {
					t.Fatal(err)
				}
			}
			// the target has only the parent table, already holding a row whose key the dump also has
			if _, err := dst.Exec(c.ddl[0]); err != nil {
				t.Fatal(err)
			}
			if _, err := dst.Exec(c.insertClient, c.bulk(1)...); err != nil {
				t.Fatal(err)
			}
			before := countUserTables(t, c.engine, dst)

			e := newEnv(t)
			enc := func(s string) string { x, _ := e.box.Encrypt(s); return x }
			srcID, _ := e.st.CreateMonitoredDatabase(e.ctx, store.MonitoredDatabase{Name: "src", EngineType: c.engine, ConnectionStringEncrypted: enc(srcDSN)})
			dstID, _ := e.st.CreateMonitoredDatabase(e.ctx, store.MonitoredDatabase{Name: "dst", EngineType: c.engine, ConnectionStringEncrypted: enc(dstDSN)})
			e.st.SetImportConnection(e.ctx, dstID, enc(dstDSN))
			exp := e.export(srcID)

			j := e.importInto(dstID, exp, ImportOptions{Mode: ModeAppend, CreateMissing: true})
			if j.Status != store.DumpFailed {
				t.Fatalf("the load should fail on the duplicate key, got %s\n%s", j.Status, logsOf(e, j.ID))
			}
			if after := countUserTables(t, c.engine, dst); after != before {
				t.Fatalf("the target has %d tables, it had %d before the failed import\n%s", after, before, logsOf(e, j.ID))
			}
			t.Logf("log:\n%s", logsOf(e, j.ID))
		})
	}
}
