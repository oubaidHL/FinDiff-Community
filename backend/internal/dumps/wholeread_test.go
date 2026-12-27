// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
)

// faulty is a table with the ids 1 to rows whose pages have a fault.
type faulty struct {
	adapters.DBAdapter
	rows    int
	skip    func(id int) bool
	circles bool
	noPages bool
	readErr error
	grow    int // rows that are added after the first count
	counts  int
}

func (f *faulty) FetchTableRowsPage(_ context.Context, _ string, _ []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	id := 0
	if after != nil {
		if f.noPages {
			return nil, common.ErrKeyNotPageable
		}
		if !f.circles {
			id = after["ID"].(int)
		}
	}
	var page []map[string]interface{}
	for id++; id <= f.rows && len(page) < limit; id++ {
		if f.skip == nil || !f.skip(id) {
			page = append(page, map[string]interface{}{"id": id})
		}
	}
	return page, nil
}

func (f *faulty) CountRows(context.Context, string) (int64, error) {
	if f.counts++; f.counts == 2 {
		f.rows += f.grow
	}
	return int64(f.rows), nil
}

func (f *faulty) EachRow(_ context.Context, _ string, portion int, handle func([]map[string]interface{}) error) error {
	if f.readErr != nil {
		return f.readErr
	}
	for id := 1; id <= f.rows; id += portion {
		var part []map[string]interface{}
		for i := id; i < id+portion && i <= f.rows; i++ {
			part = append(part, map[string]interface{}{"id": i})
		}
		if err := handle(part); err != nil {
			return err
		}
	}
	return nil
}

func TestAnExportHasEveryRowOrFails(t *testing.T) {
	third := func(id int) bool { return id%3 == 0 }
	for name, c := range map[string]struct {
		table faulty
		limit int
		want  int
		err   string
	}{
		"well":                  {table: faulty{rows: 7000}, want: 7000},
		"grows after the pages": {table: faulty{rows: 7000, grow: 10}, want: 7000},
		"skips":                 {table: faulty{rows: 7000, skip: third}, want: 7000},
		"no pages":              {table: faulty{rows: 7000, noPages: true}, want: 7000},
		"cannot be read again":  {table: faulty{rows: 7000, skip: third, readErr: errors.New("gone")}, err: "only 4667 of the 7000 rows"},
		"circles":               {table: faulty{rows: 7000, circles: true}, err: "again and again"},
		"too many for the keys": {table: faulty{rows: 7000, skip: third}, limit: 3000, err: "only 4667 of the 7000 rows"},
		"many and well":         {table: faulty{rows: 7000}, limit: 3000, want: 7000},
	} {
		t.Run(name, func(t *testing.T) {
			if c.limit > 0 {
				old := maxExportKeys
				maxExportKeys = c.limit
				defer func() { maxExportKeys = old }()
			}
			got := map[int]int{}
			err := readWhole(context.Background(), &jobCtx{svc: newEnv(t).svc}, &c.table, "t", []string{"ID"}, func(rows []map[string]interface{}) error {
				for _, r := range rows {
					got[r["id"].(int)]++
				}
				return nil
			})
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("error %v, want %q", err, c.err)
				}
				return
			}
			if err != nil || len(got) != c.want {
				t.Fatalf("%d rows, error %v; want %d", len(got), err, c.want)
			}
			for id, n := range got {
				if n != 1 {
					t.Fatalf("row %d is in the dump %d times", id, n)
				}
			}
		})
	}
}

// moving gives other rows in pages than in the second read, as a table that is being written to.
type moving struct {
	adapters.DBAdapter
	paged, whole []int
	count        int64
}

func numbered(ids []int) (rows []map[string]interface{}) {
	for i, id := range ids {
		rows = append(rows, map[string]interface{}{"id": id, "n": i})
	}
	return rows
}

func (m *moving) FetchTableRowsPage(context.Context, string, []string, map[string]interface{}, int) ([]map[string]interface{}, error) {
	return numbered(m.paged), nil
}
func (m *moving) CountRows(context.Context, string) (int64, error) { return m.count, nil }
func (m *moving) EachRow(_ context.Context, _ string, _ int, handle func([]map[string]interface{}) error) error {
	return handle(numbered(m.whole))
}

func TestTheSecondReadOfAnExport(t *testing.T) {
	for name, c := range map[string]struct {
		table moving
		want  int // -1: it must fail
	}{
		"rows deleted, added and put back": {moving{paged: []int{1, 2, 4, 5}, whole: []int{0, 1, 3, 5, 4}, count: 5}, 6},
		"a row of a key is missing":        {moving{paged: []int{1, 2}, whole: []int{1, 2, 2}, count: 3}, -1},
		"also when new rows hide it":       {moving{paged: []int{1, 2, 2, 8, 9}, whole: []int{1, 2, 2, 2, 8, 9}, count: 4}, -1},
		"both rows of a key were read":     {moving{paged: []int{1, 2, 2}, whole: []int{2, 1, 2}, count: 3}, 3},
		"no row of a key was read":         {moving{paged: []int{1}, whole: []int{1, 2, 2}, count: 3}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			got := 0
			err := readWhole(context.Background(), &jobCtx{svc: newEnv(t).svc}, &c.table, "t", []string{"id"}, func(rows []map[string]interface{}) error {
				got += len(rows)
				return nil
			})
			if c.want < 0 {
				if err == nil || !strings.HasPrefix(err.Error(), "several rows have the same key (id)") {
					t.Fatalf("%d rows, error %v", got, err)
				}
			} else if err != nil || got != c.want {
				t.Fatalf("%d rows, error %v; want %d", got, err, c.want)
			}
		})
	}
}

// SQLite allows any number of rows with an empty key, and keys that differ only in their type.
func TestAnExportOfRowsWithTheSameKey(t *testing.T) {
	e := newEnv(t)
	export := func(name, ddl string) *store.DumpJob {
		t.Helper()
		id, path := e.sqliteDB(name, false, false)
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
		job, err := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: id, CreatedBy: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return e.wait(job)
	}
	j := export("empty", `CREATE TABLE nn (k TEXT PRIMARY KEY, v INT);
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 11001)
		INSERT INTO nn SELECT CASE WHEN i > 7001 THEN 'k' || i END, i FROM n`)
	if j.Status != store.DumpFailed || !strings.Contains(j.Error, "several rows have the same key (k)") {
		t.Fatalf("%s with %d of 11001 rows: %s\n%s", j.Status, j.RowsDone, j.Error, logsOf(e, j.ID))
	}
	j = export("types", `CREATE TABLE tt (k PRIMARY KEY, v INT);
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 4000)
		INSERT INTO tt SELECT i, 1 FROM n UNION ALL SELECT CAST(i AS TEXT), 2 FROM n`)
	if j.Status != store.DumpSucceeded || j.RowsDone != 8000 {
		t.Fatalf("%s with %d of 8000 rows: %s\n%s", j.Status, j.RowsDone, j.Error, logsOf(e, j.ID))
	}
}
