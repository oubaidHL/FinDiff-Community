// SPDX-License-Identifier: AGPL-3.0-only

package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters/common"
)

func newSource(t *testing.T, stmts ...string) (*Adapter, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "src.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	a, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a, db
}

// readAll pages through a table and returns every key once, failing on a repeated or endless read.
func readAll(t *testing.T, a *Adapter, table string, pk []string, limit, want int) {
	t.Helper()
	seen := map[string]bool{}
	var after map[string]interface{}
	for {
		page, err := a.FetchTableRowsPage(context.Background(), table, pk, after, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page {
			k := common.RowKey(pk, r)
			if seen[k] {
				t.Fatalf("row %q was read twice", k)
			}
			seen[k] = true
		}
		if len(page) < limit {
			break
		}
		after = map[string]interface{}{}
		for _, c := range pk {
			after[c] = page[len(page)-1][c]
		}
	}
	if len(seen) != want {
		t.Fatalf("read %d rows, the table has %d", len(seen), want)
	}
}

func TestPagingOverADateKeyReadsEveryRowOnce(t *testing.T) {
	for _, typ := range []string{"DATE", "DATETIME", "TIMESTAMP", "TEXT"} {
		a, _ := newSource(t,
			`CREATE TABLE fx_rates (day `+typ+` NOT NULL, currency TEXT NOT NULL, rate TEXT, PRIMARY KEY (day, currency))`,
			`WITH RECURSIVE d(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM d WHERE i < 39)
			 INSERT INTO fx_rates SELECT date('2026-01-01', '+'||i||' day'), c.column1, '1.1' FROM d, (VALUES ('CHF'),('EUR'),('GBP'),('JPY'),('USD')) c`)
		readAll(t, a, "fx_rates", []string{"currency", "day"}, 7, 200)
		readAll(t, a, "fx_rates", []string{"day", "currency"}, 7, 200)
	}
}

func TestDatesAreComparedAsBeforeAndKeepTheirText(t *testing.T) {
	a, _ := newSource(t, `CREATE TABLE t (id INTEGER PRIMARY KEY, day DATE, at DATETIME, n TIMESTAMP, odd DATE)`,
		`INSERT INTO t VALUES (1, '2026-03-29', '2026-03-29 02:30:00', NULL, 'not a date')`)
	rows, err := a.FetchTableRows(context.Background(), "t")
	if err != nil {
		t.Fatal(err)
	}
	r := rows[0]
	if len(r) != 5 {
		t.Fatalf("columns: %v", r)
	}
	// Normalised values feed the row hash: they must not change between versions.
	for col, want := range map[string]string{"day": "2026-03-29T00:00:00Z", "at": "2026-03-29T02:30:00Z", "odd": "not a date"} {
		if got := common.Normalize(r[col]); got != want {
			t.Errorf("%s normalises to %q, want %q", col, got, want)
		}
	}
	if got := common.CursorText(r["at"]); got != "2026-03-29 02:30:00" {
		t.Errorf("position text %q", got)
	}
}

func TestAMissingFileIsAnErrorAndIsNotCreated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "moved-away.db")
	a, err := New(path)
	if err == nil {
		defer a.Close()
		_, err = a.GetMetadata(context.Background())
	}
	if err == nil {
		t.Fatal("a missing file was opened as an empty database")
	}
	if m, _ := filepath.Glob(path + "*"); len(m) != 0 {
		t.Fatalf("a file was created: %v", m)
	}
}

func TestForeignKeyWithoutANamedParentColumn(t *testing.T) {
	a, _ := newSource(t, `CREATE TABLE client (id INTEGER PRIMARY KEY)`, `CREATE TABLE loan (id INTEGER PRIMARY KEY, client_id INTEGER REFERENCES client)`)
	fks, err := a.GetForeignKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(fks) != 1 || fks[0].ToColumn != "id" {
		t.Fatalf("got %+v", fks)
	}
}

func TestUnusualNames(t *testing.T) {
	a, _ := newSource(t,
		`CREATE TABLE "fx.rates 2026" (id INTEGER PRIMARY KEY, "interest.rate" DATE, "say ""hi""" TEXT)`,
		`INSERT INTO "fx.rates 2026" VALUES (1, '2026-01-31', 'x'), (2, '2026-02-28', 'y')`,
		`CREATE TABLE "update" ("delete" DATE PRIMARY KEY)`,
		`INSERT INTO "update" VALUES ('2026-01-31'), ('2026-02-28')`)
	readAll(t, a, "fx.rates 2026", []string{"interest.rate"}, 1, 2)
	readAll(t, a, "update", []string{"delete"}, 1, 2)

	// One table with a dot must not make the whole list fail, nor the other lists.
	tables, err := a.GetMetadata(context.Background())
	if err != nil || len(tables) != 2 {
		t.Fatalf("listed %+v (%v), want both tables", tables, err)
	}
	for _, table := range tables {
		if len(table.Columns) == 0 {
			t.Errorf("%s has no columns", table.TableName)
		}
	}
	if _, err := a.GetForeignKeys(context.Background()); err != nil {
		t.Error(err)
	}
}
