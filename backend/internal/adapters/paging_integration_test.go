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
	"time"

	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
)

// Reading a table page by page, and resuming an incremental scan from a stored position, hand the
// last value seen back to the database. For every type a key or a "last changed" column can have,
// that must give each row exactly once.
type pagingCase struct {
	typ   string
	value string // SQL for row n (1 to 25), %d is n

	neverAPosition bool // not a type that grows, so nobody can use it to find new rows
}

const pagingRows, pagingLimit = 25, 7

func checkPaging(t *testing.T, engine, env, sqlDriver, schema string, cases []pagingCase) {
	dsn := os.Getenv(env)
	if dsn == "" {
		t.Skip(env + " is not set")
	}
	db, err := sql.Open(sqlDriver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key, table := "V", "FD_PAGING"
	if engine == "postgres" {
		key, table = "v", "fd_paging"
	}
	for _, c := range cases {
		t.Run(c.typ, func(t *testing.T) {
			db.Exec("DROP TABLE " + table)
			primaryKey := "PRIMARY KEY"
			if strings.HasSuffix(c.typ, "WITH TIME ZONE") || c.typ == "ROWVERSION" {
				primaryKey = "" // Oracle does not allow it, but it can be a "last changed" column
			}
			insert := "INSERT INTO %s VALUES (%s)"
			if c.typ == "ROWVERSION" {
				insert = "INSERT INTO %s %s"
			}
			if _, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (V %s NOT NULL %s)", table, c.typ, primaryKey)); err != nil {
				t.Fatal(err)
			}
			defer db.Exec("DROP TABLE " + table)
			for n := 1; n <= pagingRows; n++ {
				if _, err := db.Exec(fmt.Sprintf(insert, table, strings.ReplaceAll(c.value, "%d", fmt.Sprint(n)))); err != nil {
					t.Fatal(err)
				}
			}
			a, err := registry.New(engine, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			for name, position := range map[string]func(interface{}) interface{}{
				"next page":       func(v interface{}) interface{} { return v },
				"stored position": func(v interface{}) interface{} { return common.CursorText(v) },
			} {
				if name == "stored position" && c.neverAPosition {
					continue
				}
				seen := map[string]bool{}
				var after map[string]interface{}
				for {
					page, err := a.FetchTableRowsPage(context.Background(), schema+"."+table, []string{key}, after, pagingLimit)
					if err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					for _, r := range page {
						v := common.Normalize(r[key])
						if seen[v] {
							t.Fatalf("%s: %q was read twice", name, v)
						}
						seen[v] = true
					}
					if len(page) < pagingLimit {
						break
					}
					after = map[string]interface{}{key: position(page[len(page)-1][key])}
				}
				if len(seen) != pagingRows {
					t.Errorf("%s: read %d of %d rows", name, len(seen), pagingRows)
				}
			}
		})
	}
}

func TestPagingOverEveryKeyTypeMySQL(t *testing.T) {
	cases := []pagingCase{
		{"BIGINT", "9007199254740992 + %d", false},
		{"BIGINT UNSIGNED", "18446744073709551000 + %d", false},
		{"DECIMAL(30,10)", "12345678901234567890.0000000000 + %d*0.0000000001", false},
		{"DOUBLE", "%d / 3", false},
		{"DATE", "DATE_ADD('2026-03-20', INTERVAL %d DAY)", false},
		{"DATETIME", "DATE_ADD('2026-03-28 20:00:00', INTERVAL %d HOUR)", false},
		{"DATETIME(6)", "DATE_ADD('2026-03-28 20:00:00', INTERVAL %d MICROSECOND)", false},
		{"TIMESTAMP(3)", "DATE_ADD('2026-03-28 20:00:00', INTERVAL %d*1000 MICROSECOND)", false},
		{"TIME", "SEC_TO_TIME(%d*3600)", false},
		{"VARCHAR(50)", "CONCAT('é', %d, ' ''x')", false},
		{"BINARY(16)", "UNHEX(MD5(%d))", true},
	}
	checkPaging(t, "mysql", "FINDIFF_TEST_MYSQL", "mysql", "findiff_demo", cases)
	// parseTime is a common option in hand-written connection strings.
	if dsn := os.Getenv("FINDIFF_TEST_MYSQL"); dsn != "" {
		t.Setenv("FINDIFF_TEST_MYSQL", dsn+"?parseTime=true")
		checkPaging(t, "mysql", "FINDIFF_TEST_MYSQL", "mysql", "findiff_demo", cases)
	}
}

func TestPagingOverEveryKeyTypePostgres(t *testing.T) {
	checkPaging(t, "postgres", "FINDIFF_TEST_POSTGRES", "pgx", "public", []pagingCase{
		{"BIGINT", "9007199254740992 + %d", false},
		{"NUMERIC", "12345678901234567890.0000000000 + %d/10000000000.0", false},
		{"DOUBLE PRECISION", "%d / 3.0", false},
		{"REAL", "%d / 3.0", false},
		{"DATE", "DATE '2026-03-20' + %d", false},
		{"TIMESTAMP", "TIMESTAMP '2026-03-28 20:00:00' + %d * INTERVAL '1 microsecond'", false},
		{"TIMESTAMPTZ", "TIMESTAMPTZ '2026-10-24 20:00:00+02' + %d * INTERVAL '1 hour'", false},
		{"TIME", "TIME '00:00:00' + %d * INTERVAL '1 minute'", false},
		{"TEXT", "'é' || %d || ' ''x'", false},
		{"UUID", "md5('%d')::uuid", true},
		{"BYTEA", "decode(md5('%d'), 'hex')", true},
	})
}

func TestPagingOverEveryKeyTypeMSSQL(t *testing.T) {
	checkPaging(t, "mssql", "FINDIFF_TEST_MSSQL", "sqlserver", "dbo", []pagingCase{
		{"BIGINT", "9007199254740992 + %d", false},
		{"DECIMAL(30,10)", "12345678901234567890.0000000000 + CAST(%d AS DECIMAL(30,10))/10000000000", false},
		{"MONEY", "10.0000 + %d * 0.0001", false},
		{"FLOAT", "%d / 3e0", false},
		{"DATE", "DATEADD(day, %d, '20260320')", false},
		{"DATETIME", "DATEADD(ms, %d * 10, '20260328 20:00:00')", false},
		{"SMALLDATETIME", "DATEADD(minute, %d, '20260328 20:00:00')", false},
		{"DATETIME2", "DATEADD(ns, %d * 100, CAST('2026-03-28 20:00:00' AS DATETIME2))", false},
		{"DATETIMEOFFSET", "DATEADD(ns, %d * 100, CAST('2026-03-28 20:00:00 +02:00' AS DATETIMEOFFSET))", false},
		{"TIME", "DATEADD(minute, %d, CAST('10:00:00' AS TIME))", false},
		{"NVARCHAR(50)", "CONCAT(N'é', %d, N' ''x')", false},
		{"VARCHAR(50)", "CONCAT('a', %d)", false},
		{"UNIQUEIDENTIFIER", "CAST(HASHBYTES('MD5', CAST(%d AS VARCHAR(10))) AS UNIQUEIDENTIFIER)", true},
		{"ROWVERSION", "DEFAULT VALUES", false},
		{"VARBINARY(16)", "HASHBYTES('MD5', CAST(%d AS VARCHAR(10)))", true},
	})
}

func TestPagingOverEveryKeyTypeOracle(t *testing.T) {
	cases := []pagingCase{
		{"NUMBER(19)", "9007199254740992 + %d", false},
		{"NUMBER(30,10)", "12345678901234567890 + %d*0.0000000001", false},
		{"BINARY_DOUBLE", "%d / 3", false},
		{"VARCHAR2(50)", "'é' || %d || ' ''x'", false},
		{"RAW(16)", "UTL_RAW.CAST_TO_RAW('k' || %d)", true},
		{"DATE", "DATE '2026-03-28' + %d/24", false},
		{"TIMESTAMP(9)", "TIMESTAMP '2026-03-28 20:00:00' + NUMTODSINTERVAL(%d/1000000, 'SECOND')", false},
		{"TIMESTAMP(6)", "TIMESTAMP '2026-10-24 20:00:00' + NUMTODSINTERVAL(%d, 'HOUR')", false},
		{"TIMESTAMP(6) WITH TIME ZONE", "TIMESTAMP '2026-10-24 20:00:00 +02:00' + NUMTODSINTERVAL(%d, 'HOUR')", false},
		{"TIMESTAMP(6) WITH LOCAL TIME ZONE", "TIMESTAMP '2026-10-24 20:00:00 +02:00' + NUMTODSINTERVAL(%d, 'HOUR')", false},
	}
	// The driver mixes in the zone of the computer that FinDiff runs on.
	defer func(old *time.Location) { time.Local = old }(time.Local)
	for _, zone := range []string{"UTC", "Europe/Paris", "America/New_York"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		time.Local = loc
		t.Run(zone, func(t *testing.T) {
			checkPaging(t, "oracle", "FINDIFF_TEST_ORACLE", "oracle", "FINDIFF", cases)
		})
	}
}
