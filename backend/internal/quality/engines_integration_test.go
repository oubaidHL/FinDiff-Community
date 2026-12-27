// SPDX-License-Identifier: AGPL-3.0-only

package quality

// Runs the same rule set on real servers. Skipped unless the DSNs are set:
//
//	FINDIFF_TEST_PG_SRC     e.g. postgres://postgres:pgpass@localhost:55432/src?sslmode=disable
//	FINDIFF_TEST_MYSQL_SRC  e.g. root:myroot@tcp(localhost:53306)/src
//	FINDIFF_TEST_MSSQL_SRC  e.g. sqlserver://sa:Findiff!2026@localhost:11433?database=src&encrypt=disable
//	FINDIFF_TEST_ORACLE_SRC e.g. oracle://findiff:findiff@localhost:11521/FREEPDB1

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
	_ "github.com/sijms/go-ora/v2"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

func TestRulesOnRealEngines(t *testing.T) {
	cases := []struct {
		name, engine, driver, env string
		ddl                       []string
		table                     string
	}{
		{"postgres", "postgres", "pgx", "FINDIFF_TEST_PG_SRC", []string{
			`drop table if exists "order"`,
			`create table "order"(id integer, email text, qty integer, "updated" text, price double precision, label text)`,
			`insert into "order" values (1,'a@x',5,'t',10.5,'x'),(2,'a@x',7,'t',20,'y'),(3,'b@x',-3,'t',NULL,NULL),(4,NULL,NULL,'t',9999,NULL),(5,NULL,200,'t',1,'z'),(6,'b@x',50,'t',2,'z')`,
		}, "public.order"},
		{"mysql", "mysql", "mysql", "FINDIFF_TEST_MYSQL_SRC", []string{
			"drop table if exists `order`",
			"create table `order`(id int, email varchar(50), qty int, `updated` varchar(10), price double, label varchar(10))",
			"insert into `order` values (1,'a@x',5,'t',10.5,'x'),(2,'a@x',7,'t',20,'y'),(3,'b@x',-3,'t',NULL,NULL),(4,NULL,NULL,'t',9999,NULL),(5,NULL,200,'t',1,'z'),(6,'b@x',50,'t',2,'z')",
		}, ""},
		{"mssql", "mssql", "sqlserver", "FINDIFF_TEST_MSSQL_SRC", []string{
			"drop table if exists [order]",
			"create table [order](id int, email nvarchar(50), qty int, [updated] nvarchar(10), price float, label nvarchar(10))",
			"insert into [order] values (1,'a@x',5,'t',10.5,'x'),(2,'a@x',7,'t',20,'y'),(3,'b@x',-3,'t',NULL,NULL),(4,NULL,NULL,'t',9999,NULL),(5,NULL,200,'t',1,'z'),(6,'b@x',50,'t',2,'z')",
		}, ""},
		{"oracle", "oracle", "oracle", "FINDIFF_TEST_ORACLE_SRC", []string{
			`begin execute immediate 'drop table "order"'; exception when others then null; end;`,
			`create table "order"("id" number, "email" varchar2(50), "qty" number, "updated" varchar2(10), "price" binary_double, "label" varchar2(10))`,
			`insert all
			   into "order" values (1,'a@x',5,'t',10.5,'x')
			   into "order" values (2,'a@x',7,'t',20,'y')
			   into "order" values (3,'b@x',-3,'t',NULL,NULL)
			   into "order" values (4,NULL,NULL,'t',9999,NULL)
			   into "order" values (5,NULL,200,'t',1,'z')
			   into "order" values (6,'b@x',50,'t',2,'z')
			 select 1 from dual`,
		}, ""},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			dsn := os.Getenv(c.env)
			if dsn == "" {
				t.Skipf("%s not set", c.env)
			}
			db, err := sql.Open(c.driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, q := range c.ddl {
				if _, err := db.Exec(q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			key := make([]byte, 32)
			rand.Read(key)
			box, _ := crypto.New(base64.StdEncoding.EncodeToString(key))
			st, _ := store.Open(t.TempDir())
			defer st.Close()
			enc, _ := box.Encrypt(dsn)
			id, _ := st.CreateMonitoredDatabase(context.Background(), store.MonitoredDatabase{Name: "x", EngineType: c.engine, ConnectionStringEncrypted: enc})
			svc := New(st, box)

			table := c.table
			if table == "" { // MySQL qualifies with the database name
				a, _ := svc.open(context.Background(), id)
				meta, _ := a.GetMetadata(context.Background())
				a.Close()
				for _, m := range meta {
					if m.TableName == "order" {
						table = m.QualifiedName()
					}
				}
			}
			mk := func(kind string, cols []string, min, max *float64) string {
				rid, err := svc.CreateRule(context.Background(), store.QualityRule{DatabaseID: id, Kind: kind, Table: table, Columns: cols, Min: min, Max: max})
				if err != nil {
					t.Fatalf("%s %v: %v", kind, cols, err)
				}
				return rid
			}
			want := map[string][2]any{
				mk(KindUnique, []string{"email"}, nil, nil):        {StatusFail, int64(2)},
				mk(KindNotNull, []string{"label"}, nil, nil):       {StatusFail, int64(2)},
				mk(KindRange, []string{"qty"}, fp(0), fp(100)):     {StatusFail, int64(2)},
				mk(KindRange, []string{"price"}, fp(5), nil):       {StatusFail, int64(2)},
				mk(KindUnique, []string{"id"}, nil, nil):           {StatusPass, int64(0)},
				mk(KindUnique, []string{"email", "qty"}, nil, nil): {StatusPass, int64(0)},
				mk(KindNotNull, []string{"updated"}, nil, nil):     {StatusPass, int64(0)},
			}
			if _, err := svc.RunAll(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			for rid, w := range want {
				r, _ := st.GetQualityRule(context.Background(), rid)
				if r.LastStatus != w[0] || r.LastCount != w[1].(int64) {
					t.Errorf("%s: got %s/%d (err %q) want %v", r.Name, r.LastStatus, r.LastCount, r.LastError, w)
				}
			}
			// a non-numeric range is refused by the schema check on this engine's type names too
			if _, err := svc.CreateRule(context.Background(), store.QualityRule{DatabaseID: id, Kind: KindRange, Table: table, Columns: []string{"email"}, Min: fp(0)}); err == nil {
				t.Error("range on a text column accepted")
			}
		})
	}
}
