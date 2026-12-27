// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package dumps

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/store"
)

// wholeReadTables drops and makes the given tables and registers their database.
func wholeReadTables(t *testing.T, c engineCase, tables []string, ddl ...string) (*env, string, *sql.DB) {
	t.Helper()
	dsn := os.Getenv(c.srcEnv)
	if dsn == "" {
		t.Skipf("%s not set", c.srcEnv)
	}
	db, err := sql.Open(c.driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	drop := func() {
		for _, table := range tables {
			_, _ = db.Exec(`DROP TABLE ` + table)
		}
	}
	drop()
	t.Cleanup(func() { drop(); db.Close() })
	for _, q := range ddl {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	e := newEnv(t)
	enc, _ := e.box.Encrypt(dsn)
	id, err := e.st.CreateMonitoredDatabase(e.ctx, store.MonitoredDatabase{Name: c.name, EngineType: c.engine, ConnectionStringEncrypted: enc})
	if err != nil {
		t.Fatal(err)
	}
	return e, id, db
}

func exportOf(t *testing.T, e *env, id, table string) *store.DumpJob {
	t.Helper()
	a, _, err := e.svc.openSource(e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := a.GetMetadata(e.ctx)
	a.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range meta {
		if strings.EqualFold(m.TableName, table) {
			job, err := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: id, CreatedBy: "test", Options: ExportOptions{Tables: []string{m.QualifiedName()}}})
			if err != nil {
				t.Fatal(err)
			}
			return e.wait(job)
		}
	}
	t.Fatalf("no table %s", table)
	return nil
}

// A key of PostgreSQL does not hold for the tables that inherit from its table.
func TestAnExportOfAnInheritedTableHasEveryRowOrFails(t *testing.T) {
	e, id, db := wholeReadTables(t, engineCases[0], []string{"ntc", "nt"},
		`CREATE TABLE nt (id INT PRIMARY KEY, v INT)`, `CREATE TABLE ntc () INHERITS (nt)`,
		`INSERT INTO nt SELECT i, 1 FROM generate_series(1, 9000) i`, `INSERT INTO ntc SELECT i, 2 FROM generate_series(1, 9000) i`)
	if j := exportOf(t, e, id, "nt"); j.Status != store.DumpSucceeded || j.RowsDone != 18000 {
		t.Fatalf("%s with %d of 18000 rows: %s", j.Status, j.RowsDone, j.Error)
	}
	if _, err := db.Exec(`INSERT INTO ntc VALUES (0, 2)`); err != nil {
		t.Fatal(err)
	}
	if j := exportOf(t, e, id, "nt"); j.Status != store.DumpFailed || !strings.Contains(j.Error, "several rows have the same key (id)") {
		t.Fatalf("%s with %d of 18001 rows: %s\n%s", j.Status, j.RowsDone, j.Error, logsOf(e, j.ID))
	}
}

// Rows are deleted, put back and moved to the front while the table is exported.
func TestAnExportOfABusyTableSucceeds(t *testing.T) {
	const rows = 20000
	for _, c := range engineCases {
		t.Run(c.name, func(t *testing.T) {
			e, id, db := wholeReadTables(t, c, []string{"busy_rows"}, `CREATE TABLE busy_rows (id INT PRIMARY KEY, v INT)`)
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < rows; i += 500 {
				var sb strings.Builder
				for k := i; k < i+500; k++ {
					if k > i {
						sb.WriteString(" UNION ALL ")
					}
					fmt.Fprintf(&sb, "SELECT %d, 1", k)
					if c.engine == "oracle" {
						sb.WriteString(" FROM dual")
					}
				}
				if _, err := tx.Exec(`INSERT INTO busy_rows (id, v) ` + sb.String()); err != nil {
					t.Fatal(err)
				}
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			stop, done := make(chan struct{}), make(chan error, 4)
			for w := range 4 {
				go func() {
					for i := w; ; i += 4 {
						select {
						case <-stop:
							done <- nil
							return
						default:
						}
						row := (i*7919/2)*2%rows + 1 // odd numbers; the even ones stay
						for _, q := range []string{
							fmt.Sprintf(`DELETE FROM busy_rows WHERE id = %d`, row),
							fmt.Sprintf(`INSERT INTO busy_rows (id, v) SELECT %d, 2 %s WHERE NOT EXISTS (SELECT 1 FROM busy_rows WHERE id = %d)`, row, map[bool]string{true: "FROM dual"}[c.engine == "oracle" || c.engine == "mysql" || c.engine == "mariadb"], row),
							fmt.Sprintf(`INSERT INTO busy_rows (id, v) VALUES (%d, 3)`, -i-1),
							fmt.Sprintf(`DELETE FROM busy_rows WHERE id = %d`, -i-1+40),
						} {
							// Two writers may meet at a row; that is not what is tested.
							if _, err := db.Exec(q); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate") && !strings.Contains(strings.ToLower(err.Error()), "deadlock") && !strings.Contains(err.Error(), "ORA-00001") {
								done <- err
								return
							}
						}
					}
				}()
			}
			second := 0
			for range 25 {
				j := exportOf(t, e, id, "busy_rows")
				if j.Status != store.DumpSucceeded || j.RowsDone < rows/2 {
					t.Errorf("%s with %d rows: %s", j.Status, j.RowsDone, j.Error)
				}
				if strings.Contains(logsOf(e, j.ID), "once more") {
					second++
				}
			}
			close(stop)
			for range 4 {
				if err := <-done; err != nil {
					t.Error(err)
				}
			}
			t.Logf("the second read added rows in %d of 25 exports", second)
		})
	}
}
