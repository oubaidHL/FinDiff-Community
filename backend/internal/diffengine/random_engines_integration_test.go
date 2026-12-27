// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package diffengine

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// The random test against real engines, with every way of reading changed rows. Each engine runs
// when its address is set; the login must be allowed to create the tables accounts and other_table.
// See docs/DEVELOPMENT.md for the four addresses.
type engineCase struct {
	env, engine, driver string
	dialect             sqlDialect
	strategies          []string
	setup               []string
	ignoreErrors        []string // run before setup; may fail
}

var engineCases = []engineCase{
	{
		env: "FINDIFF_TEST_PG_LOGICAL", engine: "postgres", driver: "pgx",
		dialect:      sqlDialect{name: "postgres", qualified: "public.accounts", addColumn: "ALTER TABLE accounts ADD COLUMN %s INTEGER%s", withValues: true},
		strategies:   []string{"full", "watermark", "pg_logical"},
		ignoreErrors: []string{`SELECT pg_drop_replication_slot(slot_name) FROM pg_replication_slots WHERE slot_name = 'findiff_' || current_database()`, `DROP TABLE accounts`, `DROP TABLE other_table`},
		setup: []string{`CREATE TABLE accounts (id INTEGER PRIMARY KEY, amount INTEGER, note TEXT, v INTEGER, price INTEGER)`, `CREATE TABLE other_table (id INTEGER PRIMARY KEY, n INTEGER)`,
			`SELECT pg_create_logical_replication_slot('findiff_' || current_database(), 'test_decoding')`},
	},
	{
		env: "FINDIFF_TEST_MYSQL_SRC", engine: "mysql", driver: "mysql",
		dialect:      sqlDialect{name: "mysql", qualified: "", addColumn: "ALTER TABLE accounts ADD COLUMN %s INTEGER%s", withValues: true},
		strategies:   []string{"full", "watermark", "mysql_binlog"},
		ignoreErrors: []string{`DROP TABLE accounts`, `DROP TABLE other_table`},
		setup:        []string{`CREATE TABLE accounts (id INTEGER PRIMARY KEY, amount INTEGER, note VARCHAR(20), v INTEGER, price INTEGER)`, `CREATE TABLE other_table (id INTEGER PRIMARY KEY, n INTEGER)`},
	},
	{
		env: "FINDIFF_TEST_MARIADB_SRC", engine: "mariadb", driver: "mysql",
		dialect:      sqlDialect{name: "mysql", qualified: "", addColumn: "ALTER TABLE accounts ADD COLUMN %s INTEGER%s", withValues: true},
		strategies:   []string{"full", "watermark", "mysql_binlog"},
		ignoreErrors: []string{`DROP TABLE accounts`, `DROP TABLE other_table`},
		setup:        []string{`CREATE TABLE accounts (id INTEGER PRIMARY KEY, amount INTEGER, note VARCHAR(20), v INTEGER, price INTEGER)`, `CREATE TABLE other_table (id INTEGER PRIMARY KEY, n INTEGER)`},
	},
	{
		env: "FINDIFF_TEST_MSSQL", engine: "mssql", driver: "sqlserver",
		dialect:    sqlDialect{name: "mssql", qualified: "dbo.accounts", addColumn: "ALTER TABLE accounts ADD %s INTEGER%s"},
		strategies: []string{"full", "watermark", "mssql_change_tracking"},
		ignoreErrors: []string{`DROP TABLE accounts`, `DROP TABLE other_table`,
			`DECLARE @s NVARCHAR(400) = 'ALTER DATABASE ' + QUOTENAME(DB_NAME()) + ' SET CHANGE_TRACKING = ON (CHANGE_RETENTION = 2 DAYS)'; EXEC(@s)`},
		setup: []string{`CREATE TABLE accounts (id INTEGER PRIMARY KEY, amount INTEGER, note NVARCHAR(20), v INTEGER, price INTEGER)`, `CREATE TABLE other_table (id INTEGER PRIMARY KEY, n INTEGER)`,
			`ALTER TABLE accounts ENABLE CHANGE_TRACKING`, `ALTER TABLE other_table ENABLE CHANGE_TRACKING`},
	},
	{
		env: "FINDIFF_TEST_ORACLE", engine: "oracle", driver: "oracle",
		dialect:      sqlDialect{name: "oracle", qualified: "", upper: true, addColumn: "ALTER TABLE accounts ADD (%s NUMBER(10)%s)", withValues: true},
		strategies:   []string{"full", "watermark", "oracle_scn"},
		ignoreErrors: []string{`DROP TABLE accounts PURGE`, `DROP TABLE other_table PURGE`},
		setup:        []string{`CREATE TABLE accounts (id NUMBER(10) PRIMARY KEY, amount NUMBER(10), note VARCHAR2(20), v NUMBER(10), price NUMBER(10))`, `CREATE TABLE other_table (id NUMBER(10) PRIMARY KEY, n NUMBER(10))`},
	},
}

// openEngine empties the two tables and gives a fresh FinDiff that watches the database.
func (c engineCase) openEngine(t *testing.T, feed string) (*sourceFixture, sqlDialect, func()) {
	t.Helper()
	dsn := os.Getenv(c.env)
	if dsn == "" {
		t.Skip(c.env + " not set")
	}
	src, err := sql.Open(c.driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { src.Close() })
	for _, q := range c.ignoreErrors {
		_, _ = src.Exec(q)
	}
	for _, q := range c.setup {
		if _, err := src.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	d, other := c.dialect, "public.other_table"
	schema := ""
	switch c.engine {
	case "mysql", "mariadb":
		err = src.QueryRow(`SELECT DATABASE()`).Scan(&schema)
		d.qualified, other = schema+".accounts", schema+".other_table"
	case "mssql":
		other = "dbo.other_table"
	case "oracle":
		err = src.QueryRow(`SELECT USER FROM dual`).Scan(&schema)
		d.qualified, other = schema+".ACCOUNTS", schema+".OTHER_TABLE"
	}
	if err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := crypto.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f := &sourceFixture{t: t, ctx: context.Background(), st: st, box: box, svc: NewService(st, box, telemetry.New(st), nil, nil), src: src}
	enc, err := box.Encrypt(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if f.db, err = st.CreateMonitoredDatabase(f.ctx, store.MonitoredDatabase{Name: c.engine, EngineType: c.engine, ConnectionStringEncrypted: enc, SnapshotIntervalSeconds: 900, IsActive: true}); err != nil {
		t.Fatal(err)
	}
	// A second busy table reads the same feed: a table that is paused must not lose its place.
	m := f.mapTable(f.db, other)
	if err := st.UpdateTableScanSettings(f.ctx, m, feed, "", 20, nil, false); err != nil {
		t.Fatal(err)
	}
	n := 0
	touch := func() {
		n++
		q := `UPDATE other_table SET n = n + 1 WHERE id = 1`
		if n == 1 {
			q = `INSERT INTO other_table VALUES (1, 1)`
		}
		if _, err := src.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return f, d, touch
}

func TestRandomChangesOnRealEngines(t *testing.T) {
	for _, c := range engineCases {
		t.Run(c.engine, func(t *testing.T) {
			for i, strategy := range c.strategies {
				t.Run(strategy, func(t *testing.T) {
					f, d, touch := c.openEngine(t, c.strategies[2])
					rt := newRandomTest(t, f, d, randomSeed(t, int64(i+1)), strategy)
					rt.run(randomRounds(120), c.strategies, touch)
				})
			}
		})
	}
}

// Changes keep coming while the scans run, and some scans are cut off.
func TestRandomChangesDuringScansOnRealEngines(t *testing.T) {
	old := scanPageSize
	scanPageSize = 3
	defer func() { scanPageSize = old }()
	for _, c := range engineCases {
		t.Run(c.engine, func(t *testing.T) {
			for i, strategy := range c.strategies {
				t.Run(strategy, func(t *testing.T) {
					f, d, touch := c.openEngine(t, c.strategies[2])
					rt := newRandomTest(t, f, d, randomSeed(t, int64(i+1)), strategy)
					quietScan := func() {
						t.Helper()
						rt.log = append(rt.log, "-- quiet scan")
						res, err := f.svc.SnapshotDatabase(f.ctx, f.db)
						if err != nil {
							rt.fail("%v", err)
						}
						for _, r := range res {
							if r.Error != nil {
								rt.fail("%v", r.Error)
							}
						}
					}
					quietScan()
					history := replica(rt.copyOfTable())
					stopped := 0
					for round := 0; round < randomRounds(60); round++ {
						before := rt.copyOfTable()
						ctx, cancel := context.WithCancel(f.ctx)
						if rt.r.Intn(3) == 0 {
							ctx, cancel = context.WithTimeout(f.ctx, time.Duration(1+rt.r.Intn(30))*time.Millisecond)
						}
						done := make(chan error, 1)
						go func() {
							res, err := f.svc.SnapshotDatabase(ctx, f.db)
							for _, r := range res {
								err = errors.Join(err, r.Error)
							}
							done <- err
						}()
						touch()
					busy:
						for {
							select {
							case err := <-done:
								if err != nil {
									stopped++
								}
								break busy
							default:
								rt.changeRow()
							}
						}
						cancel()
						rt.log = append(rt.log, "-- the scan ended")
						history.apply(rt)
						if rt.r.Intn(3) == 0 {
							rt.restore(before)
						}
						if round%6 != 5 {
							continue
						}
						for n := 0; n <= rt.every+1; n++ {
							quietScan()
							history.apply(rt)
						}
						history.mustEqual(rt)
					}
					t.Logf("%d changes reported, %d scans cut off", rt.reported, stopped)
				})
			}
		})
	}
}

// Names that need quoting, that are SQL words, or that a browser or the read-only guard could trip
// over, in every kind of scan. The column t is the alias many queries use for the table itself.
func TestOddNamesInEveryKindOfScan(t *testing.T) {
	names := []string{"update", "sys$log", "Mixed Case", "b#1", "prêts"}
	for _, c := range engineCases {
		t.Run(c.engine, func(t *testing.T) {
			for _, strategy := range c.strategies {
				t.Run(strategy, func(t *testing.T) {
					f, d, _ := c.openEngine(t, c.strategies[2])
					run := func(q string) {
						t.Helper()
						if _, err := f.src.Exec(q); err != nil {
							t.Fatalf("%s: %v", q, err)
						}
					}
					quote := func(name string) string {
						switch c.engine {
						case "mysql", "mariadb":
							return "`" + name + "`"
						case "mssql":
							return "[" + name + "]"
						}
						return `"` + name + `"`
					}
					prefix := d.qualified[:len(d.qualified)-len("accounts")]
					id, col, order, v := quote("id"), quote("t"), quote("order"), quote("v")
					for _, name := range names {
						table := quote(name)
						_, _ = f.src.Exec("DROP TABLE " + table)
						run("CREATE TABLE " + table + " (" + id + " INTEGER PRIMARY KEY, " + col + " INTEGER, " + order + " INTEGER, " + v + " INTEGER)")
						if c.engine == "mssql" {
							run("ALTER TABLE " + table + " ENABLE CHANGE_TRACKING")
						}
						for i := 1; i <= 3; i++ {
							run(fmt.Sprintf("INSERT INTO %s VALUES (%d, 1, 1, %d)", table, i, i))
						}
						column := ""
						if strategy == "watermark" {
							column = "v"
						}
						if err := f.st.UpdateTableScanSettings(f.ctx, f.mapTable(f.db, prefix+name), strategy, column, 2, nil, false); err != nil {
							t.Fatal(err)
						}
					}
					scan := func() {
						t.Helper()
						res, err := f.svc.SnapshotDatabase(f.ctx, f.db)
						if err != nil {
							t.Fatal(err)
						}
						for _, r := range res {
							if r.Error != nil {
								t.Fatalf("%s: %v", r.TableName, r.Error)
							}
						}
					}
					scan()
					scan()
					for _, name := range names {
						table := quote(name)
						run(fmt.Sprintf("INSERT INTO %s VALUES (4, 1, 1, 4)", table))
						run(fmt.Sprintf("UPDATE %s SET %s = 7, %s = 5 WHERE %s = 2", table, order, v, id))
						run(fmt.Sprintf("DELETE FROM %s WHERE %s = 1", table, id))
					}
					for range 4 {
						scan()
					}
					for _, name := range names {
						var inserts, updates, deletes int
						if err := f.st.DB().QueryRow(`SELECT COALESCE(SUM(change_type='INSERT'),0), COALESCE(SUM(change_type='UPDATE'),0), COALESCE(SUM(change_type='DELETE'),0) FROM diff_events WHERE table_name = ?`, prefix+name).Scan(&inserts, &updates, &deletes); err != nil {
							t.Fatal(err)
						}
						if inserts != 1 || updates != 1 || deletes != 1 {
							t.Errorf("%s: %d inserts, %d updates, %d deletes reported, want 1 of each", name, inserts, updates, deletes)
						}
						run("DROP TABLE " + quote(name))
					}
				})
			}
		})
	}
}
