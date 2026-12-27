// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package adapters_test

import (
	"database/sql"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
)

func checkKeysOn(t *testing.T, engine, env, driver, schema string, cases []keyCase) {
	dsn := os.Getenv(env)
	if dsn == "" {
		t.Skip(env + " is not set")
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checkKeys(t, engine, schema, db, func() (adapters.DBAdapter, error) { return registry.New(engine, dsn) }, cases)
}

// without leaves out words that are the same as another one under a rule.
func without(list []string, same ...string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(w string) bool { return slices.Contains(same, strings.Trim(strings.TrimPrefix(w, "N"), "'")) })
}

func TestEveryRowIsReadWithAnyKeyMSSQL(t *testing.T) {
	cases := []keyCase{
		{typ: "BIT", values: []string{"0", "1"}},
		{typ: "TINYINT", values: each(12, "%d")},
		{typ: "BIGINT", values: each(12, "9007199254740992 + %d")},
		{typ: "DECIMAL(12,3)", values: each(12, "%d.125")},
		{typ: "DECIMAL(38,10)", values: each(12, "1234567890123456789012345678.0000000000 + CAST(%d AS DECIMAL(20,10))/10000000000")},
		{typ: "MONEY", values: each(12, "-5 + %d * 0.0001")},
		{typ: "SMALLMONEY", values: each(12, "%d.55")},
		{typ: "FLOAT", values: each(12, "%d / 3e0")},
		{typ: "REAL", values: each(12, "%d / 3e0")},
		{typ: "DATE", values: each(12, "DATEADD(day, %d, '20260320')")},
		{typ: "DATETIME", values: each(12, "DATEADD(ms, %d * 10 + 7, '20260328 20:00:00')")},
		{typ: "DATETIME", values: each(12, "DATEADD(ms, %d * 10 + 3, '17530101')")},
		{typ: "SMALLDATETIME", values: each(12, "DATEADD(minute, %d, '20260328 20:00:00')")},
		{typ: "DATETIME2", values: each(12, "DATEADD(ns, %d * 100, CAST('0001-01-01 20:00:00' AS DATETIME2))")},
		{typ: "DATETIME2(3)", values: each(12, "DATEADD(ms, %d, CAST('2026-03-28 20:00:00' AS DATETIME2))")},
		{typ: "DATETIMEOFFSET", values: append(each(6, "DATEADD(ns, %d * 100, CAST('2026-03-28 20:00:00 +02:00' AS DATETIMEOFFSET))"), each(6, "CAST('2026-03-28 1%d:00:00 -05:00' AS DATETIMEOFFSET)")...)},
		{typ: "TIME", values: each(12, "DATEADD(minute, %d, CAST('10:00:00' AS TIME))")},
		{typ: "TIME(3)", values: each(12, "DATEADD(ms, %d, CAST('10:00:00' AS TIME))")},
		{typ: "UNIQUEIDENTIFIER", values: each(24, "CAST(HASHBYTES('MD5', '%d') AS UNIQUEIDENTIFIER)")},
		{typ: "BINARY(4)", values: each(12, "CAST(%d * 25 AS BINARY(4))")},
		{typ: "VARBINARY(16)", values: each(24, "HASHBYTES('MD5', '%d')")},
		{typ: "HIERARCHYID", values: each(12, "CAST('/%d/2/' AS HIERARCHYID)")},
		{typ: "SQL_VARIANT", inOneGo: true, values: append(each(6, "%d"), "CAST('A-B' AS VARCHAR(9))", "CAST('AB' AS VARCHAR(9))", "N'co-op'", "CAST('20260101' AS DATETIME)", "2.5", "CAST('10:00' AS TIME)")},
	}
	for _, collation := range []string{"SQL_Latin1_General_CP1_CI_AS", "SQL_Latin1_General_CP1_CS_AS", "SQL_Latin1_General_CP850_BIN", "Latin1_General_CI_AS", "Latin1_General_CI_AI", "Latin1_General_BIN2", "Latin1_General_100_CI_AS_SC_UTF8", "French_CI_AS", "SQL_Scandinavian_CP850_CI_AS", "Danish_Norwegian_CI_AS", "Turkish_CI_AS"} {
		same := []string{}
		if strings.HasSuffix(collation, "_AI") {
			same = nil
		}
		cases = append(cases,
			keyCase{typ: "VARCHAR(40) COLLATE " + collation, values: without(words(""), same...)},
			keyCase{typ: "CHAR(20) COLLATE " + collation, values: without(words(""), same...)},
			keyCase{typ: "NVARCHAR(40) COLLATE " + collation, values: without(words("N"), same...)},
			keyCase{typ: "NCHAR(20) COLLATE " + collation, values: without(words("N"), same...)})
	}
	cases = append(cases,
		keyCase{typ: "VARCHAR(40) COLLATE Greek_CI_AS", values: append(words("N"), "N'αβγ'", "N'Ωμέγα'", "N'α-β'")},
		keyCase{typ: "VARCHAR(40) COLLATE Cyrillic_General_CI_AS", values: append(without(words("N"), "Zoé 2", "Ä1", "éa"), "N'Жук'", "N'а-б'", "N'аб'")},
		keyCase{typ: "VARCHAR(40) COLLATE Japanese_CI_AS", values: append(without(words("N"), "Zoé 2", "Ä1", "éa"), "N'カタ'", "N'漢字'")})
	checkKeysOn(t, "mssql", "FINDIFF_TEST_MSSQL", "sqlserver", "dbo.", cases)
}

func mysqlKeys() []keyCase {
	cases := []keyCase{
		{typ: "TINYINT", values: each(12, "%d - 5")},
		{typ: "BIGINT", values: each(12, "9007199254740992 + %d")},
		{typ: "BIGINT UNSIGNED", values: each(12, "18446744073709551000 + %d")},
		{typ: "DECIMAL(12,3)", values: each(12, "%d.125")},
		{typ: "DECIMAL(40,10)", values: each(12, "123456789012345678901234567890.0000000000 + %d*0.0000000001")},
		{typ: "DOUBLE", values: each(12, "%d / 3")},
		{typ: "FLOAT", values: each(12, "%d / 3")},
		{typ: "FLOAT(10,2)", values: each(12, "%d.25")},
		{typ: "BIT(4)", values: each(12, "%d")},
		{typ: "BIT(40)", values: each(12, "1099511627000 + %d")},
		{typ: "YEAR", values: each(12, "2000 + %d")},
		{typ: "DATE", values: each(12, "DATE_ADD('2026-03-20', INTERVAL %d DAY)")},
		{typ: "DATETIME", values: each(12, "DATE_ADD('2026-03-28 20:00:00', INTERVAL %d HOUR)")},
		{typ: "DATETIME(6)", values: each(12, "DATE_ADD('2026-03-28 20:00:00', INTERVAL %d MICROSECOND)")},
		{typ: "TIMESTAMP(3)", values: each(12, "DATE_ADD('2026-03-28 20:00:00', INTERVAL %d*1000 MICROSECOND)")},
		{typ: "TIME", values: append(each(9, "'%d:30:00'"), "'-10:00:00'", "'-9:00:00'", "'100:00:00'", "'838:59:59'")},
		{typ: "TIME(3)", values: each(9, "'10:00:00.%d'")},
		{typ: "BINARY(4)", values: each(12, "UNHEX(LPAD(HEX(%d * 25), 8, 'f0'))")},
		{typ: "VARBINARY(16)", values: each(24, "UNHEX(MD5(%d))")},
		{typ: "ENUM('new','paid','closed','archived','A-B','O''Neil','x,y')", values: []string{"'new'", "'paid'", "'closed'", "'archived'", "'A-B'", "'O''Neil'", "'x,y'"}},
		{typ: "ENUM('10','2','1','3')", values: []string{"'10'", "'2'", "'1'", "'3'"}},
		{typ: "SET('new','paid','closed','archived')", values: []string{"''", "'new'", "'paid'", "'closed'", "'new,closed'", "'paid,closed'", "'archived'", "'new,paid,closed,archived'"}},
	}
	for _, collation := range []string{"utf8mb4 COLLATE utf8mb4_general_ci", "utf8mb4 COLLATE utf8mb4_unicode_ci", "utf8mb4 COLLATE utf8mb4_bin", "latin1 COLLATE latin1_swedish_ci", "latin1 COLLATE latin1_general_cs", "latin1 COLLATE latin1_bin", "latin2 COLLATE latin2_czech_cs", "utf16 COLLATE utf16_unicode_ci", "utf8mb4 COLLATE utf8mb4_spanish_ci"} {
		list := words("")
		cases = append(cases, keyCase{typ: "VARCHAR(40) CHARACTER SET " + collation, values: list}, keyCase{typ: "CHAR(20) CHARACTER SET " + collation, values: list},
			keyCase{typ: "ENUM('z','b','É','A') CHARACTER SET " + collation, values: []string{"'z'", "'b'", "'É'", "'A'"}})
	}
	return cases
}

func TestEveryRowIsReadWithAnyKeyMySQL(t *testing.T) {
	cases := append(mysqlKeys(),
		keyCase{typ: "VARCHAR(40) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci", values: words("")},
		keyCase{typ: "VARCHAR(40) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_as_cs", values: words("")},
		keyCase{typ: "VARCHAR(40) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin", values: words("")},
		keyCase{typ: "VARCHAR(40) CHARACTER SET utf8mb4 COLLATE utf8mb4_de_pb_0900_ai_ci", values: words("")})
	checkKeysOn(t, "mysql", "FINDIFF_TEST_MYSQL", "mysql", "findiff_demo.", cases)
	if dsn := os.Getenv("FINDIFF_TEST_MYSQL"); dsn != "" {
		t.Setenv("FINDIFF_TEST_MYSQL", dsn+"?parseTime=true&loc=Asia%2FTokyo")
		t.Run("parseTime", func(t *testing.T) {
			checkKeysOn(t, "mysql", "FINDIFF_TEST_MYSQL", "mysql", "findiff_demo.", cases[:20])
		})
	}
}

func TestEveryRowIsReadWithAnyKeyMariaDB(t *testing.T) {
	checkKeysOn(t, "mariadb", "FINDIFF_TEST_MARIADB", "mysql", "findiff_demo.", append(mysqlKeys(),
		keyCase{typ: "UUID", values: each(24, "CONCAT(LEFT(MD5(%d),8),'-',SUBSTR(MD5(%d),9,4),'-1',SUBSTR(MD5(%d),14,3),'-8',SUBSTR(MD5(%d),18,3),'-',RIGHT(MD5(%d),12))")},
		keyCase{typ: "INET6", values: append(each(9, "'2001:db8::%d'"), "'::ffff:10.0.0.2'", "'::1'")},
		keyCase{typ: "INET4", values: each(12, "'10.0.%d.1'")},
		keyCase{typ: "VARCHAR(40) CHARACTER SET utf8mb4 COLLATE uca1400_ai_ci", values: words("")},
		keyCase{typ: "VARCHAR(40) CHARACTER SET utf8mb4 COLLATE utf8mb4_nopad_bin", values: words("")}))
}

func TestEveryRowIsReadWithAnyKeyPostgres(t *testing.T) {
	dsn := os.Getenv("FINDIFF_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("FINDIFF_TEST_POSTGRES is not set")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{`CREATE EXTENSION IF NOT EXISTS citext`, `CREATE EXTENSION IF NOT EXISTS ltree`, `DROP TYPE IF EXISTS fd_state CASCADE`, `CREATE TYPE fd_state AS ENUM ('new','paid','closed','archived')`,
		`DROP TYPE IF EXISTS fd_pair CASCADE`, `CREATE TYPE fd_pair AS (x TEXT, y INTEGER)`, `DROP DOMAIN IF EXISTS fd_code CASCADE`, `CREATE DOMAIN fd_code AS VARCHAR(40)`, `DROP DOMAIN IF EXISTS fd_dstate CASCADE`, `CREATE DOMAIN fd_dstate AS fd_state`,
		`DROP COLLATION IF EXISTS fd_ci CASCADE`, `CREATE COLLATION fd_ci (provider = icu, locale = 'und-u-ks-level2', deterministic = false)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	defer func() {
		for _, q := range []string{`DROP DOMAIN fd_dstate, fd_code CASCADE`, `DROP TYPE fd_state, fd_pair CASCADE`, `DROP COLLATION fd_ci CASCADE`} {
			db.Exec(q)
		}
	}()
	states := []string{"'new'", "'paid'", "'closed'", "'archived'"}
	checkKeysOn(t, "postgres", "FINDIFF_TEST_POSTGRES", "pgx", "public.", []keyCase{
		{typ: "SMALLINT", values: each(12, "%d")}, {typ: "BIGINT", values: each(12, "9007199254740992 + %d")}, {typ: "BOOLEAN", values: []string{"true", "false"}},
		{typ: "NUMERIC", values: append(each(12, "12345678901234567890.0000000000 + %d/10000000000.0"), "'NaN'", "'Infinity'", "'-Infinity'")},
		{typ: "NUMERIC(12,3)", values: each(12, "%d.125")}, {typ: "MONEY", values: each(12, "'%d00.50'::money")},
		{typ: "REAL", values: append(each(12, "%d / 3.0"), "'NaN'", "'Infinity'")}, {typ: "DOUBLE PRECISION", values: append(each(12, "%d / 3.0"), "'NaN'", "'-Infinity'")},
		{typ: "DATE", values: append(each(12, "DATE '2026-03-20' + %d"), "'infinity'", "'-infinity'", "'0044-03-15 BC'")},
		{typ: "TIMESTAMP", values: append(each(12, "TIMESTAMP '2026-03-28 20:00:00' + %d * INTERVAL '1 microsecond'"), "'infinity'", "'-infinity'")},
		{typ: "TIMESTAMPTZ", values: append(each(12, "TIMESTAMPTZ '2026-10-24 20:00:00+02' + %d * INTERVAL '1 hour'"), "'infinity'")},
		{typ: "TIME", values: each(12, "TIME '00:00:00' + %d * INTERVAL '1 minute'")}, {typ: "TIMETZ", values: append(each(9, "'10:0%d:00+02'"), "'09:30:00-05'", "'09:30:00+05'", "'24:00:00+00'")},
		{typ: "INTERVAL", values: append(each(9, "'%d months 3 days'"), "'40 days'", "'-1 day'", "'100:00:00'", "'1 year 2 mons 3 days 04:05:06.7'")},
		{typ: "TEXT", values: words("")}, {typ: "VARCHAR(40)", values: words("")}, {typ: "CHAR(20)", values: words("")}, {typ: `TEXT COLLATE "C"`, values: words("")}, {typ: `TEXT COLLATE "en-x-icu"`, values: words("")}, {typ: `TEXT COLLATE fd_ci`, values: words("")},
		{typ: "CITEXT", values: words("")}, {typ: "NAME", values: words("")}, {typ: `"char"`, values: []string{"'a'", "'B'", "'c'", "'_'"}}, {typ: "fd_code", values: words("")},
		{typ: "UUID", values: each(24, "md5('%d')::uuid")}, {typ: "BYTEA", values: each(24, "decode(md5('%d'), 'hex')")},
		{typ: "fd_state", values: states}, {typ: "fd_dstate", values: states, inOneGo: true}, {typ: "fd_pair", values: each(12, "ROW('a-b', %d)::fd_pair"), inOneGo: true},
		{typ: "INET", values: each(12, "'10.0.%d.1'")}, {typ: "CIDR", values: each(12, "'10.%d.0.0/16'")}, {typ: "MACADDR", values: each(9, "'08:00:2b:01:02:0%d'")}, {typ: "MACADDR8", values: each(9, "'08:00:2b:01:02:03:04:0%d'")},
		{typ: "BIT(4)", values: each(12, "%d::bit(4)")}, {typ: "VARBIT", values: each(12, "('1' || %d::bit(4)::text)::varbit")},
		{typ: "INTEGER[]", values: each(12, "ARRAY[%d, 2]")}, {typ: "TEXT[]", values: append(each(6, "ARRAY['a-b', '%d']"), "ARRAY['ab','x,y']", "ARRAY['a \"q\"']")}, {typ: "INT4RANGE", values: each(12, "int4range(%d, 20)")}, {typ: "JSONB", values: append(each(9, `'{"a": %d}'`), "'[1]'", "'\"x\"'", "'null'")},
		{typ: "OID", values: each(12, "%d")}, {typ: "XID8", values: each(12, "'%d'::xid8")}, {typ: "PG_LSN", values: each(12, "'0/%d'")}, {typ: "LTREE", values: each(12, "'top.x%d'")}, {typ: "TSVECTOR", values: each(12, "'w%d x'::tsvector")},
	})
}

func TestEveryRowIsReadWithAnyKeyOracle(t *testing.T) {
	cases := []keyCase{
		{typ: "NUMBER(19)", values: each(12, "9007199254740992 + %d")}, {typ: "NUMBER", values: append(each(12, "%d / 3"), "1e-50", "-2.5", "1e60")}, {typ: "NUMBER(38,10)", values: each(12, "1234567890123456789012345678 + %d*0.0000000001")},
		{typ: "FLOAT", values: each(12, "%d / 7")}, {typ: "BINARY_FLOAT", values: append(each(12, "%d / 3"), "BINARY_FLOAT_INFINITY")}, {typ: "BINARY_DOUBLE", values: append(each(12, "%d / 3"), "BINARY_DOUBLE_NAN")},
		{typ: "VARCHAR2(40)", values: words("")}, {typ: "CHAR(20)", values: words("")}, {typ: "NVARCHAR2(40)", values: append(words("N"), "N'漢字'")}, {typ: "NCHAR(20)", values: words("N")},
		{typ: "RAW(16)", values: each(24, "STANDARD_HASH(TO_CHAR(%d), 'MD5')")},
		{typ: "DATE", values: each(12, "DATE '2026-03-28' + %d/24")}, {typ: "DATE", values: append(each(6, "DATE '-0044-03-15' + %d"), each(3, "DATE '9999-12-0%d'")...)},
		{typ: "TIMESTAMP(9)", values: each(12, "TIMESTAMP '2026-03-28 20:00:00' + NUMTODSINTERVAL(%d/1000000, 'SECOND')")},
		{typ: "TIMESTAMP(6) WITH LOCAL TIME ZONE", values: each(12, "TIMESTAMP '2026-10-24 20:00:00 +02:00' + NUMTODSINTERVAL(%d, 'HOUR')")},
		{typ: "INTERVAL DAY TO SECOND", values: append(each(12, "NUMTODSINTERVAL(%d, 'HOUR')"), "NUMTODSINTERVAL(-30, 'HOUR')")}, {typ: "INTERVAL YEAR TO MONTH", values: append(each(12, "NUMTOYMINTERVAL(%d * 5, 'MONTH')"), "NUMTOYMINTERVAL(-7, 'MONTH')")},
		{typ: "ROWID", values: each(12, "DBMS_ROWID.ROWID_CREATE(1, 100, 4, %d, 1)")},
	}
	defer func(old *time.Location) { time.Local = old }(time.Local)
	time.Local, _ = time.LoadLocation("America/New_York")
	checkKeysOn(t, "oracle", "FINDIFF_TEST_ORACLE", "oracle", "FINDIFF.", cases)

	// The settings of a country, as an administrator may set them for every session.
	db, err := sql.Open("oracle", os.Getenv("FINDIFF_TEST_ORACLE"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, rule := range []string{"FRENCH NLS_COMP=BINARY", "BINARY_CI NLS_COMP=LINGUISTIC"} {
		if _, err := db.Exec(`CREATE OR REPLACE TRIGGER fd_country AFTER LOGON ON SCHEMA BEGIN EXECUTE IMMEDIATE 'ALTER SESSION SET NLS_SORT=` + rule + ` NLS_NUMERIC_CHARACTERS='', '' NLS_DATE_FORMAT=''DD.MM.RR'''; END;`); err != nil {
			t.Fatal(err)
		}
		t.Run(rule, func(t *testing.T) {
			defer db.Exec(`DROP TRIGGER fd_country`)
			checkKeysOn(t, "oracle", "FINDIFF_TEST_ORACLE", "oracle", "FINDIFF.", append(cases, keyCase{typ: "VARCHAR2(41)", values: append(words(""), "'ZOE'", "'a_B'")}))
		})
	}
}
