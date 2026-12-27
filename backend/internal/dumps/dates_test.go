// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"database/sql"
	"testing"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestDatesOfASQLiteDatabaseSurviveExportAndImport(t *testing.T) {
	e := newEnv(t)
	src, srcPath := e.sqliteDB("src", false, false)
	dst, dstPath := e.sqliteDB("dst", false, true)
	open := func(path string) *sql.DB {
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open(srcPath)
	for _, q := range []string{
		`CREATE TABLE fx_rates (day DATE NOT NULL, currency TEXT NOT NULL, seen DATETIME, rate TEXT, PRIMARY KEY (day, currency))`,
		// more rows than one export page
		`WITH RECURSIVE d(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM d WHERE i < 999)
		 INSERT INTO fx_rates SELECT date('2024-01-01', '+'||i||' day'), c.column1, datetime('2024-01-01', '+'||i||' hour'), '1.0'||i FROM d, (VALUES ('CHF'),('EUR'),('USD')) c`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if j := e.importInto(dst, e.export(src), ImportOptions{Mode: "append", CreateMissing: true}); j.Status != store.DumpSucceeded {
		t.Fatalf("import: %s %s", j.Status, j.Error)
	}
	// The unary plus reads the stored text instead of the driver's parsed time.
	content := func(path string) (n int, all string) {
		if err := open(path).QueryRow(`SELECT COUNT(*), GROUP_CONCAT(v, x'0a') FROM (SELECT +day || ' ' || currency || ' ' || +seen || ' ' || rate AS v FROM fx_rates ORDER BY day, currency)`).Scan(&n, &all); err != nil {
			t.Fatal(err)
		}
		return n, all
	}
	n, want := content(srcPath)
	got, have := content(dstPath)
	if n != 3000 || got != n || have != want {
		t.Fatalf("the copy differs: %d rows, want %d\nfirst: %.80q\nwant:  %.80q", got, n, have, want)
	}
}
