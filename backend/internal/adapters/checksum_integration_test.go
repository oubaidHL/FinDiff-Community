// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package adapters_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
)

// The in-database checksum decides that a table did not change and skips reading it, so it must
// react to every change a full read would see, however small. Set FINDIFF_TEST_<ENGINE> to a
// connection string to run it, for example
//
//	FINDIFF_TEST_MYSQL='root:findiff@tcp(localhost:3307)/findiff_demo'
type checksumCase struct{ typ, before, after string }

func checkEveryChangeIsSeen(t *testing.T, engine, env, sqlDriver, schema string, cases []checksumCase) {
	dsn := os.Getenv(env)
	if dsn == "" {
		t.Skip(env + " is not set")
	}
	db, err := sql.Open(sqlDriver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, err := registry.New(engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for i, c := range cases {
		t.Run(c.typ, func(t *testing.T) {
			table := fmt.Sprintf("FD_CHECKSUM_%d", i)
			if engine == "postgres" {
				table = strings.ToLower(table)
			}
			exec := func(q string) {
				t.Helper()
				if _, err := db.Exec(q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			db.Exec("DROP TABLE " + table)
			exec(fmt.Sprintf("CREATE TABLE %s (ID INT NOT NULL PRIMARY KEY, V %s)", table, c.typ))
			defer db.Exec("DROP TABLE " + table)
			exec(fmt.Sprintf("INSERT INTO %s VALUES (1, %s)", table, c.before))
			name := schema + "." + table
			v := "V"
			if engine == "postgres" {
				v = "v"
			}
			state := func() (string, string) {
				t.Helper()
				_, sum, err := a.TableChecksum(context.Background(), name, []string{"ID", v})
				if err != nil && err != adapters.ErrChecksumNotSupported {
					t.Fatal(err)
				}
				rows, err := a.FetchTableRows(context.Background(), name)
				if err != nil {
					t.Fatal(err)
				}
				// the pages of a scan must give the same value, the first page and the ones after it
				for _, after := range []map[string]interface{}{nil, {"ID": 0, "id": 0}} {
					id := "ID"
					if engine == "postgres" {
						id = "id"
					}
					page, err := a.FetchTableRowsPage(context.Background(), name, []string{id}, after, 10)
					if err != nil || len(page) != 1 {
						t.Fatalf("page after %v: %d rows, %v", after, len(page), err)
					}
					if p, all := common.Normalize(page[0][v]), common.Normalize(rows[0][v]); p != all {
						t.Fatalf("page after %v gives %q, a full read %q", after, p, all)
					}
				}
				return sum, common.Normalize(rows[0][v])
			}
			sum1, v1 := state()
			if again, _ := state(); again != sum1 {
				t.Fatalf("the checksum of an unchanged table moved: %s, %s", sum1, again)
			}
			exec(fmt.Sprintf("UPDATE %s SET V = %s", table, c.after))
			sum2, v2 := state()
			if v1 == v2 {
				t.Fatalf("a full read shows %q for both %s and %s", v1, c.before, c.after)
			}
			if sum1 == sum2 && sum1 != "" {
				t.Fatalf("%q became %q and the checksum did not move", v1, v2)
			}
		})
	}
}

func TestChecksumSeesEveryChangeMySQL(t *testing.T) {
	checkEveryChangeIsSeen(t, "mysql", "FINDIFF_TEST_MYSQL", "mysql", "findiff_demo", []checksumCase{
		{"DECIMAL(20,6)", "1.000001", "1.000002"},
		{"DECIMAL(38,10)", "12345678901234567890.1234567891", "12345678901234567890.1234567892"},
		{"DOUBLE", "1234567.891234", "1234567.891235"},
		{"FLOAT", "16777216", "16777218"},
		{"FLOAT", "1.234567", "1.234568"},
		{"DATE", "'2026-03-29'", "'2026-03-30'"},
		{"DATETIME(6)", "'2026-03-29 02:30:00.000001'", "'2026-03-29 02:30:00.000002'"},
		{"TIME(3)", "'10:00:00.001'", "'10:00:00.002'"},
		{"BINARY(4)", "0x00FF00FE", "0x00FF00FD"},
		{"VARBINARY(16)", "0xFFFE", "0xFFFD"},
		{"BLOB", "0x80", "0x81"},
		{"BIT(8)", "b'10000001'", "b'10000010'"},
		{"JSON", `'{"a":1}'`, `'{"a":2}'`},
		{"VARCHAR(50)", "'é'", "'è'"},
		{"VARCHAR(50)", "'a'", "'A'"},
		{"VARCHAR(50)", "'a'", "'a '"},
		{"VARCHAR(50)", "''", "NULL"},
	})
}

func TestChecksumSeesEveryChangePostgres(t *testing.T) {
	checkEveryChangeIsSeen(t, "postgres", "FINDIFF_TEST_POSTGRES", "pgx", "public", []checksumCase{
		{"NUMERIC", "12345678901234567890.1234567891", "12345678901234567890.1234567892"},
		{"DOUBLE PRECISION", "0.1", "0.10000000000000002"},
		{"REAL", "1.234567", "1.234568"},
		{"MONEY", "'10.01'", "'10.02'"},
		{"DATE", "'2026-03-29'", "'2026-03-30'"},
		{"TIMESTAMP", "'2026-03-29 02:30:00.000001'", "'2026-03-29 02:30:00.000002'"},
		{"TIMESTAMPTZ", "'2026-10-25 02:30:00+02'", "'2026-10-25 02:30:00+01'"},
		{"INTERVAL", "'1 day'", "'2 days'"},
		{"BYTEA", `'\xFFFE'`, `'\xFFFD'`},
		{"UUID", "'6F9619FF-8B86-D011-B42D-00C04FC964FF'", "'6F9619FF-8B86-D011-B42D-00C04FC964FE'"},
		{"JSONB", `'{"a":1}'`, `'{"a":2}'`},
		{"JSONB", `'{"a":12345678901234567890}'`, `'{"a":12345678901234567891}'`},
		{"INT[]", "'{1,2}'", "'{1,3}'"},
		{"TEXT", "'a'", "'a '"},
		{"TEXT", "''", "NULL"},
	})
}

func TestChecksumSeesEveryChangeMSSQL(t *testing.T) {
	checkEveryChangeIsSeen(t, "mssql", "FINDIFF_TEST_MSSQL", "sqlserver", "dbo", []checksumCase{
		{"DECIMAL(20,6)", "1.000001", "1.000002"},
		{"MONEY", "10.0001", "10.0002"},
		{"SMALLMONEY", "10.0001", "10.0002"},
		{"FLOAT", "1234567.891", "1234567.892"},
		{"FLOAT", "0.1", "0.10000000000000002"},
		{"FLOAT", "-0.1", "-0.10000000000000002"},
		{"FLOAT", "-1.7976931348623157E308", "1.7976931348623157E308"},
		{"REAL", "1.234567", "1.234568"},
		{"REAL", "-1.234567", "-1.234568"},
		{"DATE", "'2026-03-29'", "'2026-03-30'"},
		{"DATETIME", "'2026-03-29T02:30:00.003'", "'2026-03-29T02:30:00.007'"},
		{"DATETIME", "'2026-03-29T02:30:01'", "'2026-03-29T02:30:02'"},
		{"SMALLDATETIME", "'2026-03-29T02:30:00'", "'2026-03-29T02:31:00'"},
		{"DATETIME2", "'2026-03-29T02:30:00.0000001'", "'2026-03-29T02:30:00.0000002'"},
		{"DATETIMEOFFSET", "'2026-03-29T02:30:00.0000001+02:00'", "'2026-03-29T02:30:00.0000002+02:00'"},
		{"TIME", "'10:00:00.0000001'", "'10:00:00.0000002'"},
		{"VARBINARY(16)", "0xFFFE", "0xFFFD"},
		{"VARBINARY(16)", "0x41", "0x4100"},
		{"BINARY(4)", "0x01", "0x02"},
		{"IMAGE", "0x41", "0x4100"},
		{"HIERARCHYID", "hierarchyid::Parse('/1/')", "hierarchyid::Parse('/2/')"},
		{"SQL_VARIANT", "CAST(0.1 AS FLOAT)", "CAST(0.10000000000000002 AS FLOAT)"},
		{"SQL_VARIANT", "CAST(10.0001 AS MONEY)", "CAST(10.0002 AS MONEY)"},
		{"UNIQUEIDENTIFIER", "'6F9619FF-8B86-D011-B42D-00C04FC964FF'", "'6F9619FF-8B86-D011-B42D-00C04FC964FE'"},
		{"XML", "'<a>1</a>'", "'<a>2</a>'"},
		{"BIT", "0", "1"},
		{"NVARCHAR(50)", "N'é'", "N'è'"},
		{"NVARCHAR(50)", "N'a'", "N'a '"},
		{"NVARCHAR(50)", "N''", "NULL"},
		{"NVARCHAR(MAX)", "REPLICATE(CAST(N'x' AS NVARCHAR(MAX)), 9000) + N'1'", "REPLICATE(CAST(N'x' AS NVARCHAR(MAX)), 9000) + N'2'"},
	})
}

func TestChecksumSeesEveryChangeOracle(t *testing.T) {
	checkEveryChangeIsSeen(t, "oracle", "FINDIFF_TEST_ORACLE", "oracle", "FINDIFF", []checksumCase{
		{"NUMBER(38,10)", "1234567890123456789012.0000000001", "1234567890123456789012.0000000002"},
		{"NUMBER", "0.1", "0.11"},
		{"BINARY_DOUBLE", "1234567.891", "1234567.892"},
		{"BINARY_FLOAT", "1.234567", "1.234568"},
		{"DATE", "DATE '2026-03-29'", "TO_DATE('2026-03-29 10:00:01','YYYY-MM-DD HH24:MI:SS')"},
		{"DATE", "DATE '1926-03-29'", "DATE '2026-03-29'"},
		{"TIMESTAMP(9)", "TIMESTAMP '2026-03-29 02:30:00.000000001'", "TIMESTAMP '2026-03-29 02:30:00.000000002'"},
		{"TIMESTAMP(6)", "TIMESTAMP '2026-03-29 02:30:00.1'", "TIMESTAMP '2026-03-29 14:30:00.1'"},
		{"TIMESTAMP(6) WITH TIME ZONE", "TIMESTAMP '2026-03-29 02:30:00.1 +01:00'", "TIMESTAMP '2026-03-29 02:30:00.1 +02:00'"},
		{"RAW(4)", "HEXTORAW('FFFE')", "HEXTORAW('FFFD')"},
		{"VARCHAR2(50)", "'é'", "'è'"},
		{"VARCHAR2(50)", "'a'", "'a '"},
		{"NVARCHAR2(50)", "N'日'", "N'本'"},
		{"CLOB", "'one'", "'two'"},
		{"BLOB", "HEXTORAW('FFFE')", "HEXTORAW('FFFD')"},
		{"VARCHAR2(50)", "'a'", "NULL"},
	})
}

// A column may have the name that a query gives to the row.
func TestChecksumSeesEveryColumnWhateverItsName(t *testing.T) {
	dsn := os.Getenv("FINDIFF_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("FINDIFF_TEST_POSTGRES is not set")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, err := registry.New("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DROP TABLE IF EXISTS fd_names`)
	exec(`CREATE TABLE fd_names (id INT PRIMARY KEY, t TEXT, findiff_row TEXT, rate NUMERIC)`)
	defer db.Exec(`DROP TABLE fd_names`)
	exec(`INSERT INTO fd_names VALUES (1, 'x', 'y', 1.5)`)
	sum := func() string {
		t.Helper()
		_, s, err := a.TableChecksum(context.Background(), "public.fd_names", []string{"id", "t", "findiff_row", "rate"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := sum()
	exec(`UPDATE fd_names SET rate = 2.5`)
	if sum() == before {
		t.Fatal("the rate changed and the checksum did not")
	}
}

// Only a FLOAT without a fixed number of decimals was read rounded by version 1.1.1.
func TestRoundedColumnsMySQL(t *testing.T) {
	dsn := os.Getenv("FINDIFF_TEST_MYSQL")
	if dsn == "" {
		t.Skip("FINDIFF_TEST_MYSQL is not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.Exec(`DROP TABLE FD_FLOATS`)
	if _, err := db.Exec(`CREATE TABLE FD_FLOATS (id INT PRIMARY KEY, f FLOAT, g FLOAT(10,2), d DOUBLE)`); err != nil {
		t.Fatal(err)
	}
	defer db.Exec(`DROP TABLE FD_FLOATS`)
	a, err := registry.New("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	got, err := a.(interface {
		RoundedColumns(context.Context, string) ([]string, error)
	}).RoundedColumns(context.Background(), "findiff_demo.FD_FLOATS")
	if err != nil || len(got) != 1 || got[0] != "f" {
		t.Fatalf("got %v, %v, want f", got, err)
	}
}
