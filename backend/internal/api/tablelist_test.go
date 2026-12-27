// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/store"
)

func (a *testApp) monitor(engine, dsn string) (id string) {
	a.t.Helper()
	enc, err := a.srv.box.Encrypt(dsn)
	if err != nil {
		a.t.Fatal(err)
	}
	if id, err = a.store.CreateMonitoredDatabase(context.Background(), store.MonitoredDatabase{Name: "shop", EngineType: engine, ConnectionStringEncrypted: enc}); err != nil {
		a.t.Fatal(err)
	}
	return id
}

func (a *testApp) sqliteFile(ddl string) string {
	a.t.Helper()
	path := filepath.Join(a.t.TempDir(), "shop.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		a.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(ddl); err != nil {
		a.t.Fatal(err)
	}
	return path
}

const notListed = "is not in the table list of this database"

// The login of a database can often read more than that database. A name that is not in
// the scanned list is refused by every route that reads a table, and never scanned.
func TestTablesOutsideTheDatabaseAreNotRead(t *testing.T) {
	type outside struct{ engine, dsn, table string }
	cases := map[string]outside{
		"sqlite system table": {"sqlite", "", "sqlite_master"},
		"sqlite other name":   {"sqlite", "", "main.loans"},
	}
	for name, c := range map[string]outside{ // a database server, when the variable is set
		"postgres": {"postgres", "FINDIFF_TEST_PG_SRC", "pg_catalog.pg_authid"},
		"mysql":    {"mysql", "FINDIFF_TEST_MYSQL_SRC", "mysql.user"},
		"mariadb":  {"mariadb", "FINDIFF_TEST_MARIADB_SRC", "mysql.global_priv"},
		"mssql":    {"mssql", "FINDIFF_TEST_MSSQL_SRC", "master.sys.databases"},
		"oracle":   {"oracle", "FINDIFF_TEST_ORACLE_SRC", "SYS.USER_USERS"},
	} {
		if c.dsn = os.Getenv(c.dsn); c.dsn != "" {
			cases[name] = c
		}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			a := newTestApp(t)
			a.addUser("eda", auth.RoleEditor)
			eda := a.signIn("eda")
			if c.dsn == "" {
				c.dsn = a.sqliteFile(`create table loans(id integer primary key); insert into loans values (1)`)
			}
			db := a.monitor(c.engine, c.dsn)
			mapping := "/api/databases/" + db + "/table-mappings/" + url.PathEscape(c.table)
			if r := a.call(eda, "PUT", mapping, `{"is_monitored":true}`); r.status != 400 || !strings.Contains(r.body, notListed) {
				t.Errorf("mapping: %d %s", r.status, r.body)
			}
			if r := a.call(eda, "PUT", mapping, `{"is_monitored":false}`); r.status != 400 {
				t.Errorf("new mapping, switched off: %d %s", r.status, r.body)
			}
			if r := a.call(eda, "POST", "/api/databases/"+db+"/ai/auto-profile", `{"table_name":"`+c.table+`"}`); r.status != 400 || !strings.Contains(r.body, notListed) {
				t.Errorf("auto-profile: %d %s", r.status, r.body)
			}
			if r := a.call(eda, "POST", "/api/databases/"+db+"/quality-rules", `{"kind":"not_null","table":"`+c.table+`","columns":["name"]}`); r.status != 400 {
				t.Errorf("quality rule: %d %s", r.status, r.body)
			}

			// A mapping from before the check.
			ctx := context.Background()
			if _, err := a.store.UpsertTableMapping(ctx, store.TableMapping{DatabaseID: db, RawTableName: c.table, IsMonitored: true}); err != nil {
				t.Fatal(err)
			}
			r := a.call(eda, "POST", "/api/databases/"+db+"/snapshot", "")
			var res []snapshotResultResponse
			if err := json.Unmarshal([]byte(r.body), &res); err != nil || len(res) != 1 || res[0].RowCount != 0 || !strings.Contains(res[0].Error, notListed) {
				t.Errorf("scan: %d %s", r.status, r.body)
			}
			if s, err := a.store.GetLatestSnapshot(ctx, db, c.table); err != nil || s != nil {
				t.Errorf("rows were stored: %v %v", s, err)
			}
			if r := a.call(eda, "PUT", mapping, `{"is_monitored":true}`); r.status != 400 {
				t.Errorf("saving it again: %d %s", r.status, r.body)
			}
			if r := a.call(eda, "PUT", mapping, `{"is_monitored":false}`); r.status != 200 {
				t.Errorf("switching it off: %d %s", r.status, r.body)
			}
		})
	}
}

func TestListedTablesCanBeMapped(t *testing.T) {
	a := newTestApp(t)
	a.addUser("eda", auth.RoleEditor)
	eda := a.signIn("eda")
	path := a.sqliteFile(`create table "sys$log"(id integer primary key); create table "50% off"(id integer primary key)`)
	db := a.monitor("sqlite", path)
	// Browsers send $ as %24.
	for _, name := range []string{"sys%24log", "50%25%20off"} {
		if r := a.call(eda, "PUT", "/api/databases/"+db+"/table-mappings/"+name, `{"is_monitored":true}`); r.status != 200 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	// Mapping many tables does not read the schema each time: the file is not needed again.
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	if r := a.call(eda, "PUT", "/api/databases/"+db+"/table-mappings/sys%24log", `{"is_monitored":true}`); r.status != 200 {
		t.Errorf("second save: %d %s", r.status, r.body)
	}
	if r := a.call(eda, "PUT", "/api/databases/nope/table-mappings/x", `{"is_monitored":true}`); r.status != 404 {
		t.Errorf("unknown database: %d %s", r.status, r.body)
	}
	// Another connection has its own list.
	enc, _ := a.srv.box.Encrypt(a.sqliteFile(`create table other(id integer primary key)`))
	if _, err := a.store.DB().Exec(`update monitored_databases set connection_string_encrypted = ? where id = ?`, enc, db); err != nil {
		t.Fatal(err)
	}
	if r := a.call(eda, "PUT", "/api/databases/"+db+"/table-mappings/sys%24log", `{"is_monitored":true}`); r.status != 400 {
		t.Errorf("table of the former connection: %d %s", r.status, r.body)
	}
}
