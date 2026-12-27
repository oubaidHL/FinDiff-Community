// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package mssql

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"
)

// A row that is deleted while the change feed is being read must come as deleted, not as a row whose
// values are all empty. The writer works all the time, so that this happens many times.
func TestARowDeletedWhileTheFeedIsReadIsNotEmptied(t *testing.T) {
	dsn := os.Getenv("FINDIFF_TEST_MSSQL")
	if dsn == "" {
		t.Skip("FINDIFF_TEST_MSSQL is not set")
	}
	db, err := sql.Open("sqlserver", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_, _ = db.Exec(`DECLARE @s NVARCHAR(400) = 'ALTER DATABASE ' + QUOTENAME(DB_NAME()) + ' SET CHANGE_TRACKING = ON (CHANGE_RETENTION = 2 DAYS)'; EXEC(@s)`)
	_, _ = db.Exec(`DROP TABLE fd_feed`)
	exec(`CREATE TABLE fd_feed (a INT, b INT, v NVARCHAR(20), PRIMARY KEY (a, b))`)
	defer db.Exec(`DROP TABLE fd_feed`)
	exec(`ALTER TABLE fd_feed ENABLE CHANGE_TRACKING`)

	stop, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				stopped <- nil
				return
			default:
			}
			if _, err := db.Exec(fmt.Sprintf(`INSERT INTO fd_feed SELECT TOP 200 %d, ROW_NUMBER() OVER (ORDER BY object_id), 'x' FROM sys.all_objects`, i)); err != nil {
				stopped <- err
				return
			}
			if _, err := db.Exec(fmt.Sprintf(`UPDATE fd_feed SET v = 'y' WHERE a = %d; DELETE FROM fd_feed WHERE a <= %d`, i, i-2)); err != nil {
				stopped <- err
				return
			}
		}
	}()

	a, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	live, deleted, since := 0, 0, int64(0)
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); {
		rows, version, err := a.FetchRowsChangedSinceVersion(context.Background(), "dbo.fd_feed", []string{"a", "b"}, since)
		if err != nil {
			t.Fatal(err)
		}
		since = max(since, version)
		for _, r := range rows {
			if r.Deleted {
				deleted++
				continue
			}
			live++
			if len(r.Data) != 3 || r.Data["a"] != r.PrimaryKey["a"] || r.Data["b"] != r.PrimaryKey["b"] || r.Data["v"] == nil {
				t.Fatalf("row %v came with the values %v", r.PrimaryKey, r.Data)
			}
		}
	}
	close(stop)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if live == 0 || deleted == 0 {
		t.Fatalf("%d live and %d deleted rows: nothing was tried", live, deleted)
	}
	t.Logf("%d live and %d deleted rows", live, deleted)
}
