// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

// Package adapters_test integration coverage for the scale work (Tier 1):
// keyset pagination and in-database checksums, run against real engines via
// docker-compose.dev.yml rather than mocked, since the whole point of this
// code is subtle per-engine SQL dialect correctness (placeholder syntax,
// row-limiting clauses, hash functions) that a mock can't catch.
//
// Run with: docker compose -f docker-compose.dev.yml up -d
//
//	go test -tags=integration ./internal/adapters/... -run TestScale -v
package adapters_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/mssql"
	"github.com/networkini/findiff/backend/internal/adapters/mysql"
	"github.com/networkini/findiff/backend/internal/adapters/oracle"
	"github.com/networkini/findiff/backend/internal/adapters/postgres"
	"github.com/networkini/findiff/backend/internal/adapters/sqlite"
)

const bulkTableRowCount = 50000
const pageSize = 4096

func TestScalePaginationPostgres(t *testing.T) {
	db := rawSQLOpen(t, "pgx", "postgres://postgres:findiff@localhost:5433/findiff_demo?sslmode=disable")
	defer db.Close()
	seedBulkTableIfNeeded(t, db, `
		CREATE TABLE IF NOT EXISTS tbl_bulk_test (id BIGINT PRIMARY KEY, val TEXT);
		INSERT INTO tbl_bulk_test (id, val)
		SELECT g, 'v' || g FROM generate_series(1, 50000) g
		ON CONFLICT (id) DO NOTHING`)

	a, err := postgres.New("postgres://postgres:findiff@localhost:5433/findiff_demo?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	assertFullPagination(t, a, "tbl_bulk_test")
}

func TestScalePaginationMySQL(t *testing.T) {
	db := rawSQLOpen(t, "mysql", "root:findiff@tcp(localhost:3307)/findiff_demo")
	defer db.Close()
	seedMySQLFamilyBulkTable(t, db)

	a, err := mysql.New("root:findiff@tcp(localhost:3307)/findiff_demo")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	assertFullPagination(t, a, "tbl_bulk_test")
}

func TestScalePaginationMariaDB(t *testing.T) {
	db := rawSQLOpen(t, "mysql", "root:findiff@tcp(localhost:3308)/findiff_demo")
	defer db.Close()
	seedMySQLFamilyBulkTable(t, db)

	a, err := mysql.New("root:findiff@tcp(localhost:3308)/findiff_demo")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	assertFullPagination(t, a, "tbl_bulk_test")
}

func TestScalePaginationMSSQL(t *testing.T) {
	db := rawSQLOpen(t, "sqlserver", "sqlserver://sa:Findiff!2026@localhost:1434?database=findiff_demo")
	defer db.Close()
	seedBulkTableIfNeeded(t, db, `
		IF OBJECT_ID('tbl_bulk_test', 'U') IS NULL
		BEGIN
			CREATE TABLE tbl_bulk_test (id BIGINT PRIMARY KEY, val NVARCHAR(50));
			;WITH t1 AS (SELECT 1 n UNION ALL SELECT 1), t2 AS (SELECT a.n FROM t1 a CROSS JOIN t1 b),
			     t3 AS (SELECT a.n FROM t2 a CROSS JOIN t2 b), t4 AS (SELECT a.n FROM t3 a CROSS JOIN t3 b),
			     t5 AS (SELECT a.n FROM t4 a CROSS JOIN t4 b), nums AS (SELECT ROW_NUMBER() OVER (ORDER BY (SELECT NULL)) AS rn FROM t5)
			INSERT INTO tbl_bulk_test (id, val)
			SELECT rn, CONCAT('v', rn) FROM nums WHERE rn <= 50000;
		END`)

	a, err := mssql.New("sqlserver://sa:Findiff!2026@localhost:1434?database=findiff_demo")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	assertFullPagination(t, a, "tbl_bulk_test")
}

func TestScalePaginationOracle(t *testing.T) {
	db := rawSQLOpen(t, "oracle", "oracle://findiff:findiff@localhost:1522/FREEPDB1")
	defer db.Close()
	var exists int
	_ = db.QueryRow(`SELECT COUNT(*) FROM user_tables WHERE table_name = 'TBL_BULK_TEST'`).Scan(&exists)
	if exists == 0 {
		mustExec(t, db, `CREATE TABLE tbl_bulk_test (id NUMBER PRIMARY KEY, val VARCHAR2(50))`)
		mustExec(t, db, `INSERT INTO tbl_bulk_test (id, val) SELECT LEVEL, 'v' || LEVEL FROM dual CONNECT BY LEVEL <= 50000`)
		mustExec(t, db, `COMMIT`)
	}

	a, err := oracle.New("oracle://findiff:findiff@localhost:1522/FREEPDB1")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	// Oracle uppercases unquoted identifiers, so the real column FinDiff's
	// own GetMetadata would report back is "ID", not "id" — matching that
	// here rather than assuming lowercase like the other 4 engines.
	assertFullPaginationWithPK(t, a, "TBL_BULK_TEST", "ID")
}

// seedBulkTableIfNeeded runs a create+insert script that's already
// idempotent on its own (CREATE TABLE IF NOT EXISTS / ON CONFLICT DO
// NOTHING, or an existence guard) — used for Postgres and MSSQL, whose SQL
// dialects make that straightforward in one statement.
func seedBulkTableIfNeeded(t *testing.T, db *sql.DB, script string) {
	t.Helper()
	if _, err := db.Exec(script); err != nil {
		t.Fatalf("seeding bulk test table: %v", err)
	}
}

// seedMySQLFamilyBulkTable is split out because MySQL/MariaDB's recursive
// CTE depth limit needs a session variable bumped first, and the variable
// name itself differs between the two (cte_max_recursion_depth vs
// max_recursive_iterations) — see the two callers.
func seedMySQLFamilyBulkTable(t *testing.T, db *sql.DB) {
	t.Helper()
	var count int
	err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = 'tbl_bulk_test'`).Scan(&count)
	if err == nil && count > 0 {
		return
	}
	mustExec(t, db, `CREATE TABLE IF NOT EXISTS tbl_bulk_test (id BIGINT PRIMARY KEY, val VARCHAR(50))`)
	// MariaDB doesn't recognize MySQL's cte_max_recursion_depth (and vice
	// versa for max_recursive_iterations) — setting an unknown one is an
	// error on both, so try each and ignore failure rather than detecting
	// which server this is ahead of time.
	db.Exec(`SET @@cte_max_recursion_depth = 60000`)
	db.Exec(`SET SESSION max_recursive_iterations = 60000`)
	mustExec(t, db, `
		INSERT INTO tbl_bulk_test (id, val)
		WITH RECURSIVE seq AS (
			SELECT 1 AS n
			UNION ALL
			SELECT n+1 FROM seq WHERE n < 50000
		)
		SELECT n, CONCAT('v', n) FROM seq`)
}

func TestScalePaginationSQLite(t *testing.T) {
	path := os.TempDir() + "/findiff_scale_test.db"
	if err := os.WriteFile(path, nil, 0o600); err != nil { // an empty file is an empty database
		t.Fatal(err)
	}
	a, err := sqlite.New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	defer os.Remove(path)

	ctx := context.Background()
	if _, err := a.FetchTableRowsPage(ctx, "tbl_bulk_test", []string{"id"}, nil, 1); err == nil {
		t.Fatal("expected an error querying a table that doesn't exist yet")
	}

	// SQLite adapter has no direct SQL-exec method in the DBAdapter
	// interface, so seed it through the same driver the adapter itself
	// uses rather than adding a test-only backdoor to the interface.
	seedSQLite(t, path)

	assertFullPagination(t, a, "tbl_bulk_test")
}

// assertFullPagination pages through an entire bulkTableRowCount-row table
// in fixed-size batches and confirms every row is seen exactly once, in
// strictly increasing key order, with no gaps — the property that actually
// matters for a multi-terabyte table: memory use per page is constant
// regardless of table size, and the scan is complete and non-duplicating.
func assertFullPagination(t *testing.T, a adapters.DBAdapter, tableName string) {
	t.Helper()
	assertFullPaginationWithPK(t, a, tableName, "id")
}

func assertFullPaginationWithPK(t *testing.T, a adapters.DBAdapter, tableName, pkColumn string) {
	t.Helper()
	ctx := context.Background()

	seen := make(map[int64]bool, bulkTableRowCount)
	var after map[string]interface{}
	var lastID int64 = -1
	pages := 0

	for {
		rows, err := a.FetchTableRowsPage(ctx, tableName, []string{pkColumn}, after, pageSize)
		if err != nil {
			t.Fatalf("FetchTableRowsPage: %v", err)
		}
		if len(rows) == 0 {
			break
		}
		pages++
		if len(rows) > pageSize {
			t.Fatalf("page returned %d rows, want <= %d", len(rows), pageSize)
		}

		for _, row := range rows {
			id, err := toInt64(row[pkColumn])
			if err != nil {
				t.Fatalf("row missing usable %s column: %v (%v)", pkColumn, row, err)
			}
			if id <= lastID {
				t.Fatalf("pagination out of order or overlapping: got id %d after %d", id, lastID)
			}
			lastID = id
			if seen[id] {
				t.Fatalf("row %d seen twice", id)
			}
			seen[id] = true
		}

		last := rows[len(rows)-1]
		after = map[string]interface{}{pkColumn: last[pkColumn]}

		if len(rows) < pageSize {
			break
		}
	}

	if len(seen) != bulkTableRowCount {
		t.Fatalf("saw %d distinct rows, want %d (pages=%d)", len(seen), bulkTableRowCount, pages)
	}
	if pages < 2 {
		t.Fatalf("expected multiple pages for a %d-row table with page size %d, got %d", bulkTableRowCount, pageSize, pages)
	}
	t.Logf("%s: %d rows across %d pages, no gaps/dupes", tableName, len(seen), pages)
}

// assertChecksumDetectsChange proves the fast-path property that actually
// matters: the same query twice is stable, and a real UPDATE changes it.
// mutate/revert let each engine use its own SQL to flip one value and put
// it back, since there's no generic UPDATE in the read-only DBAdapter
// interface (by design — FinDiff itself never writes to monitored
// databases).
func assertChecksumDetectsChange(t *testing.T, a adapters.DBAdapter, tableName string, columns []string, mutate, revert func()) {
	t.Helper()
	ctx := context.Background()

	count1, sum1, err := a.TableChecksum(ctx, tableName, columns)
	if err != nil {
		if err == adapters.ErrChecksumNotSupported {
			t.Skip("checksum not supported by this engine")
		}
		t.Fatalf("TableChecksum (baseline): %v", err)
	}

	count1b, sum1b, err := a.TableChecksum(ctx, tableName, columns)
	if err != nil {
		t.Fatalf("TableChecksum (repeat): %v", err)
	}
	if count1 != count1b || sum1 != sum1b {
		t.Fatalf("checksum not stable across repeated calls with no changes: (%d,%s) vs (%d,%s)", count1, sum1, count1b, sum1b)
	}

	mutate()
	defer revert()

	count2, sum2, err := a.TableChecksum(ctx, tableName, columns)
	if err != nil {
		t.Fatalf("TableChecksum (after mutate): %v", err)
	}
	if sum1 == sum2 {
		t.Fatalf("checksum did not change after mutating a row: both %s (count %d -> %d)", sum1, count1, count2)
	}
	t.Logf("%s: checksum before=%s after=%s (changed correctly)", tableName, sum1, sum2)
}

func TestScaleChecksumPostgres(t *testing.T) {
	a, err := postgres.New("postgres://postgres:findiff@localhost:5433/findiff_demo?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	db := rawSQLOpen(t, "pgx", "postgres://postgres:findiff@localhost:5433/findiff_demo?sslmode=disable")
	defer db.Close()
	assertChecksumDetectsChange(t, a, "tbl_loans",
		[]string{"loan_id", "customer_name", "principal_amount", "rate_code", "status", "opened_date"},
		func() { mustExec(t, db, "UPDATE tbl_loans SET status='TEST_TMP' WHERE loan_id='L6'") },
		func() { mustExec(t, db, "UPDATE tbl_loans SET status='PENDING' WHERE loan_id='L6'") })
}

func TestScaleChecksumMySQL(t *testing.T) {
	a, err := mysql.New("root:findiff@tcp(localhost:3307)/findiff_demo")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	db := rawSQLOpen(t, "mysql", "root:findiff@tcp(localhost:3307)/findiff_demo")
	defer db.Close()
	assertChecksumDetectsChange(t, a, "tbl_loans",
		[]string{"loan_id", "customer_name", "principal_amount", "rate_code", "status", "opened_date"},
		func() { mustExec(t, db, "UPDATE tbl_loans SET status='TEST_TMP' WHERE loan_id='L6'") },
		func() { mustExec(t, db, "UPDATE tbl_loans SET status='PENDING' WHERE loan_id='L6'") })
}

func TestScaleChecksumMSSQL(t *testing.T) {
	a, err := mssql.New("sqlserver://sa:Findiff!2026@localhost:1434?database=findiff_demo")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	db := rawSQLOpen(t, "sqlserver", "sqlserver://sa:Findiff!2026@localhost:1434?database=findiff_demo")
	defer db.Close()
	assertChecksumDetectsChange(t, a, "tbl_loans",
		[]string{"loan_id", "customer_name", "principal_amount", "rate_code", "status", "opened_date"},
		func() { mustExec(t, db, "UPDATE tbl_loans SET status='TEST_TMP' WHERE loan_id='L6'") },
		func() { mustExec(t, db, "UPDATE tbl_loans SET status='PENDING' WHERE loan_id='L6'") })
}

func TestScaleChecksumOracle(t *testing.T) {
	a, err := oracle.New("oracle://findiff:findiff@localhost:1522/FREEPDB1")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	db := rawSQLOpen(t, "oracle", "oracle://findiff:findiff@localhost:1522/FREEPDB1")
	defer db.Close()
	assertChecksumDetectsChange(t, a, "TBL_LOANS",
		[]string{"LOAN_ID", "CUSTOMER_NAME", "PRINCIPAL_AMOUNT", "RATE_CODE", "STATUS", "OPENED_DATE"},
		func() { mustExec(t, db, "UPDATE tbl_loans SET status='TEST_TMP' WHERE loan_id='L6'") },
		func() {
			mustExec(t, db, "UPDATE tbl_loans SET status='PENDING' WHERE loan_id='L6'")
			mustExec(t, db, "COMMIT")
		})
}

func TestScaleChecksumSQLiteUnsupported(t *testing.T) {
	path := os.TempDir() + "/findiff_scale_checksum_test.db"
	os.Remove(path)
	defer os.Remove(path)
	if err := os.WriteFile(path, nil, 0o600); err != nil { // an empty file is an empty database
		t.Fatal(err)
	}
	a, err := sqlite.New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	_, _, err = a.TableChecksum(context.Background(), "anything", []string{"col"})
	if err != adapters.ErrChecksumNotSupported {
		t.Fatalf("expected ErrChecksumNotSupported, got %v", err)
	}
}

// TestScaleOracleSCNIncremental proves Tier 3's Oracle-specific path end to
// end against the real container: ROWDEPENDENCIES detection, a real change
// bumping ORA_ROWSCN, the incremental fetch picking it up, the cursor
// advancing, and — the subtle part that's easy to get wrong — the pseudo-
// column never leaking into the row data used for hashing (which would
// cause false-positive UPDATEs on every unrelated row sharing the same
// data block).
func TestScaleOracleSCNIncremental(t *testing.T) {
	a, err := oracle.New("oracle://findiff:findiff@localhost:1522/FREEPDB1")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	scn, ok := any(a).(adapters.SCNIncrementalSupport)
	if !ok {
		t.Fatal("oracle.Adapter must implement adapters.SCNIncrementalSupport")
	}

	rowLevel, err := scn.SupportsRowLevelSCN(context.Background(), "FINDIFF.TBL_LOANS")
	if err != nil {
		t.Fatalf("SupportsRowLevelSCN: %v", err)
	}
	t.Logf("TBL_LOANS row-level SCN (ROWDEPENDENCIES) enabled: %v", rowLevel)

	db := rawSQLOpen(t, "oracle", "oracle://findiff:findiff@localhost:1522/FREEPDB1")
	defer db.Close()

	// Establish a baseline cursor from whatever has already happened to
	// the table in this test run (order-independent from other tests).
	rows0, maxSCN0, err := scn.FetchRowsChangedSinceSCN(context.Background(), "TBL_LOANS", 0, 1000)
	if err != nil {
		t.Fatalf("FetchRowsChangedSinceSCN (baseline): %v", err)
	}
	if len(rows0) == 0 {
		t.Fatal("expected at least the seeded rows on the first fetch since SCN 0")
	}
	for _, row := range rows0 {
		if _, present := row["ORA_ROWSCN"]; present {
			t.Fatal("ORA_ROWSCN leaked into row data — this would corrupt row hashing")
		}
	}

	mustExec(t, db, "UPDATE tbl_loans SET status='TEST_SCN' WHERE loan_id='L1'")
	mustExec(t, db, "COMMIT")

	rows1, maxSCN1, err := scn.FetchRowsChangedSinceSCN(context.Background(), "TBL_LOANS", maxSCN0, 1000)
	if err != nil {
		t.Fatalf("FetchRowsChangedSinceSCN (after mutate): %v", err)
	}
	if maxSCN1 <= maxSCN0 {
		t.Fatalf("expected cursor to advance past %d after a real change, got %d", maxSCN0, maxSCN1)
	}
	found := false
	for _, row := range rows1 {
		if row["LOAN_ID"] == "L1" {
			found = true
			if row["STATUS"] != "TEST_SCN" {
				t.Fatalf("expected L1's fetched status to be TEST_SCN, got %v", row["STATUS"])
			}
		}
	}
	if !found {
		t.Fatalf("expected the changed row L1 in the incremental fetch, got %d rows: %+v", len(rows1), rows1)
	}
	t.Logf("SCN advanced %d -> %d, incremental fetch returned %d candidate row(s)", maxSCN0, maxSCN1, len(rows1))

	mustExec(t, db, "UPDATE tbl_loans SET status='ACTIVE' WHERE loan_id='L1'")
	mustExec(t, db, "COMMIT")
}

// TestScaleMSSQLChangeTracking proves Tier 3's MSSQL-specific path end to
// end against the real container. This test assumes the DBA has already
// enabled Change Tracking on findiff_demo/tbl_loans (FinDiff itself never
// issues that DDL) — see the setup command in the test's failure message
// if SupportsChangeTracking comes back false.
func TestScaleMSSQLChangeTracking(t *testing.T) {
	a, err := mssql.New("sqlserver://sa:Findiff!2026@localhost:1434?database=findiff_demo")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ct, ok := any(a).(adapters.ChangeTrackingSupport)
	if !ok {
		t.Fatal("mssql.Adapter must implement adapters.ChangeTrackingSupport")
	}

	supported, err := ct.SupportsChangeTracking(context.Background(), "dbo.tbl_loans")
	if err != nil {
		t.Fatalf("SupportsChangeTracking: %v", err)
	}
	if !supported {
		t.Skip("Change Tracking not enabled on dbo.tbl_loans for this test run — see docker exec setup in the test suite notes")
	}

	baseVersion, err := ct.CurrentChangeVersion(context.Background())
	if err != nil {
		t.Fatalf("CurrentChangeVersion: %v", err)
	}

	db := rawSQLOpen(t, "sqlserver", "sqlserver://sa:Findiff!2026@localhost:1434?database=findiff_demo")
	defer db.Close()
	mustExec(t, db, "UPDATE tbl_loans SET status='TEST_CT' WHERE loan_id='L4'")
	// L6 has no tbl_loan_payments rows in the seed, but tbl_loan_status_history
	// does reference it — clear that first so the delete itself doesn't
	// trip an FK constraint.
	mustExec(t, db, "DELETE FROM tbl_loan_status_history WHERE loan_id='L6'")
	mustExec(t, db, "DELETE FROM tbl_loans WHERE loan_id='L6'")

	rows, maxVersion, err := ct.FetchRowsChangedSinceVersion(context.Background(), "dbo.tbl_loans", []string{"loan_id"}, baseVersion)
	if err != nil {
		t.Fatalf("FetchRowsChangedSinceVersion: %v", err)
	}
	if maxVersion <= baseVersion {
		t.Fatalf("expected version to advance past %d, got %d", baseVersion, maxVersion)
	}

	foundUpdate, foundDelete := false, false
	for _, r := range rows {
		if _, present := r.PrimaryKey["__ct_pk_0"]; present {
			t.Fatal("internal __ct_pk_ key leaked into PrimaryKey map")
		}
		if r.Deleted {
			if r.PrimaryKey["loan_id"] == "L6" {
				foundDelete = true
			}
			continue
		}
		if _, present := r.Data["__ct_op"]; present {
			t.Fatal("__ct_op leaked into row data — would corrupt hashing")
		}
		if r.PrimaryKey["loan_id"] == "L4" {
			foundUpdate = true
			if r.Data["status"] != "TEST_CT" {
				t.Fatalf("expected L4's status TEST_CT, got %v", r.Data["status"])
			}
		}
	}
	if !foundUpdate {
		t.Fatalf("expected an update row for L4 in %+v", rows)
	}
	if !foundDelete {
		t.Fatalf("expected a delete row for L6 in %+v", rows)
	}
	t.Logf("version %d -> %d, %d changed row(s) reported (precise, not block-level, deletes included)", baseVersion, maxVersion, len(rows))

	mustExec(t, db, "UPDATE tbl_loans SET status='ACTIVE' WHERE loan_id='L4'")
	mustExec(t, db, "INSERT INTO tbl_loans (loan_id, customer_name, principal_amount, rate_code, status, opened_date) VALUES ('L6', 'Priya Nair', 9000.00, 'T2', 'PENDING', '2026-03-18')")
	mustExec(t, db, "INSERT INTO tbl_loan_status_history (history_id, loan_id, status, changed_at) VALUES ('H5', 'L6', 'PENDING', '2026-03-18T14:20:00')")
}

func rawSQLOpen(t *testing.T, driver, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func mustExec(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.Exec(query); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func toInt64(v interface{}) (int64, error) {
	switch n := v.(type) {
	case int64:
		return n, nil
	case int32:
		return int64(n), nil
	case int:
		return int64(n), nil
	case float64:
		return int64(n), nil
	case []byte:
		var out int64
		_, err := fmt.Sscanf(string(n), "%d", &out)
		return out, err
	case string:
		var out int64
		_, err := fmt.Sscanf(n, "%d", &out)
		return out, err
	default:
		return 0, fmt.Errorf("unhandled id type %T", v)
	}
}

// seedSQLite populates the bulk test table through a second, direct
// database/sql connection to the same file — sqlite.Adapter deliberately
// exposes no raw-exec method (it's read-only by contract), so tests reach
// around it the same way a real user's own tooling would have created the
// table in the first place.
func seedSQLite(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec("CREATE TABLE tbl_bulk_test (id INTEGER PRIMARY KEY, val TEXT)"); err != nil {
		t.Fatalf("sqlite create table: %v", err)
	}

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare("INSERT INTO tbl_bulk_test (id, val) VALUES (?, ?)")
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= bulkTableRowCount; i++ {
		if _, err := stmt.Exec(i, fmt.Sprintf("v%d", i)); err != nil {
			t.Fatalf("sqlite insert: %v", err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// A watermark is stored as text. Oracle must still find exactly the newer rows for every date
// type, whatever the time zone of the machine FinDiff runs on.
func TestScaleOracleWatermarkDates(t *testing.T) {
	dsn := "oracle://findiff:findiff@localhost:1522/FREEPDB1"
	db := rawSQLOpen(t, "oracle", dsn)
	defer db.Close()
	for _, q := range []string{
		`DROP TABLE IF EXISTS tbl_watermark_test`,
		`CREATE TABLE tbl_watermark_test (id NUMBER PRIMARY KEY, d DATE, ts TIMESTAMP, tz TIMESTAMP WITH TIME ZONE)`,
		`INSERT INTO tbl_watermark_test SELECT LEVEL, DATE '2026-01-01' + LEVEL/24, TIMESTAMP '2026-01-01 00:00:00.5' + NUMTODSINTERVAL(LEVEL, 'HOUR'), TIMESTAMP '2026-01-01 00:00:00.5 +02:00' + NUMTODSINTERVAL(LEVEL, 'HOUR') FROM dual CONNECT BY LEVEL <= 5`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	a, err := oracle.New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := context.Background()
	const table = "FINDIFF.TBL_WATERMARK_TEST"
	for _, col := range []string{"D", "TS", "TZ"} {
		rows, err := a.FetchTableRowsPage(ctx, table, []string{col}, nil, 3)
		if err != nil || len(rows) != 3 {
			t.Fatalf("%s: %d rows, %v", col, len(rows), err)
		}
		cursor := common.Normalize(rows[2][col])
		rows, err = a.FetchTableRowsPage(ctx, table, []string{col}, map[string]interface{}{col: cursor}, 100)
		if err != nil || len(rows) != 2 {
			t.Errorf("%s after %s: %d rows, want 2 (%v)", col, cursor, len(rows), err)
		}
		newest, err := a.MaxValue(ctx, table, col)
		if err != nil || common.Normalize(newest) != common.Normalize(rows[1][col]) {
			t.Errorf("%s: newest is %v, want %v (%v)", col, newest, rows[1][col], err)
		}
	}
}
