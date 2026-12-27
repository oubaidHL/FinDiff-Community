// SPDX-License-Identifier: AGPL-3.0-only

package adapters_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
)

// A table is read in pages: ordered by its key, each page after the last key of the one before. That
// is only complete when the database sorts a key by the same rule by which it compares it with a
// value sent to it. Where it does not, rows are skipped without any error. So for every type that
// can be a key: all rows must be read, each once, with the column first and last in the key.
type keyCase struct {
	typ    string
	values []string // SQL, all different for the database

	inOneGo bool // no type for pages: the engine must say so instead of reading
}

// rowsPerValue rows share each value of the type; with keyPage rows in a page every page but by
// chance ends in the middle of such a group.
const rowsPerValue, keyPage = 5, 7

// words are texts on which the usual rules disagree: upper and lower case, accents, signs that one
// rule skips and another counts, digits.
func words(prefix string) []string {
	var out []string
	for _, w := range []string{"A-B 3", "AB 2", "AB-1", "ab 4", "a_b", "O''Neil 5", "ONeil 6", "Smith-Jones", "Smith Jones", "SmithJones", "Zoe", "Zoé 2", "éa", "eb", "Ä1", "z", "[x]", "_9", "10", "9", "~", "co-op", "coop 1", "con"} {
		out = append(out, prefix+"'"+w+"'")
	}
	return out
}

// each gives n values made from one pattern with the number in it.
func each(n int, pattern string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = strings.ReplaceAll(pattern, "%d", fmt.Sprint(i+1))
	}
	return out
}

func checkKeys(t *testing.T, engine, schema string, db *sql.DB, open func() (adapters.DBAdapter, error), cases []keyCase) {
	upper := engine == "oracle"
	for _, c := range cases {
		for _, place := range []string{"first", "last"} {
			t.Run(c.typ+"/"+place, func(t *testing.T) {
				a, err := open()
				if err != nil {
					t.Fatal(err)
				}
				defer a.Close()
				key, number := "a_key", "b_no"
				if place == "last" {
					key, number = "b_key", "a_no"
				}
				const table = "fd_keys"
				_, _ = db.Exec("DROP TABLE " + table)
				numberType := "INTEGER"
				if upper {
					numberType = "NUMBER(10)"
				}
				first, second := key+" "+c.typ+" NOT NULL", number+" "+numberType+" NOT NULL"
				keys := []string{key, number}
				if place == "last" {
					first, second, keys = second, first, []string{number, key}
				}
				if _, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (%s, %s, PRIMARY KEY (%s, %s))", table, first, second, keys[0], keys[1])); err != nil {
					t.Fatal(err)
				}
				defer db.Exec("DROP TABLE " + table)
				for _, v := range c.values {
					for n := 1; n <= rowsPerValue; n++ {
						if _, err := db.Exec(fmt.Sprintf("INSERT INTO %s (%s, %s) VALUES (%s, %d)", table, key, number, v, n)); err != nil {
							t.Fatalf("%s: %v", v, err)
						}
					}
				}
				name := schema + table
				if upper {
					name = strings.ToUpper(name)
					keys = []string{strings.ToUpper(keys[0]), strings.ToUpper(keys[1])}
				}
				ctx := context.Background()
				all, err := a.FetchTableRows(ctx, name)
				if err != nil {
					t.Fatal(err)
				}
				want := map[string]bool{}
				for _, r := range all {
					want[common.RowKey(keys, r)] = true
				}
				if len(want) != len(c.values)*rowsPerValue {
					t.Fatalf("the table has %d different rows, the test wrote %d", len(want), len(c.values)*rowsPerValue)
				}
				n, err := a.(adapters.WholeReader).CountRows(ctx, name)
				if err != nil || n != int64(len(all)) {
					t.Fatalf("counted %d of %d: %v", n, len(all), err)
				}
				whole := 0
				err = a.(adapters.WholeReader).EachRow(ctx, name, keyPage, func(rows []map[string]interface{}) error {
					for _, r := range rows {
						if len(rows) <= keyPage && want[common.RowKey(keys, r)] {
							whole++
						}
					}
					return nil
				})
				if err != nil || whole != len(want) {
					t.Fatalf("in one go: %d of %d, %v", whole, len(want), err)
				}
				var got []string
				var after map[string]interface{}
				for len(got) <= 2*len(want) {
					page, err := a.FetchTableRowsPage(ctx, name, keys, after, keyPage)
					if c.inOneGo && errors.Is(err, common.ErrKeyNotPageable) {
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					for _, r := range page {
						got = append(got, common.RowKey(keys, r))
					}
					if len(page) < keyPage {
						break
					}
					last := page[len(page)-1]
					after = map[string]interface{}{keys[0]: last[keys[0]], keys[1]: last[keys[1]]}
				}
				if c.inOneGo {
					t.Fatal("this key was read in pages")
				}
				slices.Sort(got)
				different := slices.Compact(slices.Clone(got))
				if len(different) != len(want) || len(got) != len(want) {
					t.Errorf("read %d rows, %d different ones, of %d", len(got), len(different), len(want))
				}
			})
		}
	}
}

func TestEveryRowIsReadWithAnyKeySQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE other (x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	checkKeys(t, "sqlite", "", db, func() (adapters.DBAdapter, error) { return registry.New("sqlite", path) }, []keyCase{
		{typ: "INTEGER", values: each(12, "9007199254740992 + %d")},
		{typ: "REAL", values: each(12, "%d / 3.0")},
		{typ: "DECIMAL(10,2)", values: each(12, "%d.25")},
		{typ: "NUMERIC", values: append(each(6, "%d.5"), each(6, "'text %d'")...)},
		{typ: "TEXT", values: words("")},
		{typ: "TEXT COLLATE NOCASE", values: slices.DeleteFunc(words(""), func(w string) bool { return w == "'z'" })},
		{typ: "TEXT COLLATE RTRIM", values: words("")},
		{typ: "VARCHAR(20)", values: each(12, "'%d'")},
		{typ: "BLOB", values: each(12, "x'ff%d0'")[:9]},
		{typ: "MYBLOB", values: []string{"1", "2.5", "'0'", "'b'", "x'00'", "x'ff'", "-3", "'é'", "10", "'11'"}},
		{typ: "BOOLEAN", values: []string{"0", "1", "2", "3"}},
		{typ: "DATE", values: each(9, "'2024-01-0%d'")},
		{typ: "DATE", values: []string{"'2024-01-01'", "'2024-01-02 10:00:00'", "'2024-01-03T10:00:00Z'", "20240104", "2460000.5", "'not a date'", "''", "'05.01.2024'"}},
		{typ: "DATETIME", values: each(9, "'2024-01-01 0%d:00:00'")},
		{typ: "DATETIME", values: each(9, "'2024-01-01 00:00:00.%d00'")},
		{typ: "DATETIME", values: each(9, "'2024-01-01 00:00:00.12%d+02:00'")},
		{typ: "TIMESTAMP", values: each(9, "'2024-01-01T00:00:0%dZ'")},
		{typ: "TIMESTAMP", values: each(9, "170000000%d")},
		{typ: "TIME", values: each(9, "'0%d:00:00'")},
	})
}

// SQLite alone allows an empty value in a key. It sorts first.
func TestRowsAfterAnEmptyKeyAreRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE t (a TEXT, b INTEGER, PRIMARY KEY (a, b))`); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"(NULL, 1)", "(NULL, 2)", "(NULL, 3)", "('x', NULL)", "('x', 1)", "('x', 2)", "('y', 1)"} {
		if _, err := db.Exec("INSERT INTO t VALUES " + v); err != nil {
			t.Fatal(err)
		}
	}
	a, err := registry.New("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for limit := 1; limit <= 7; limit++ {
		read := 0
		var after map[string]interface{}
		for {
			page, err := a.FetchTableRowsPage(context.Background(), "t", []string{"a", "b"}, after, limit)
			if err != nil {
				t.Fatal(err)
			}
			read += len(page)
			if len(page) < limit {
				break
			}
			after = page[limit-1]
		}
		if read != 7 {
			t.Errorf("%d rows in a page: read %d of 7", limit, read)
		}
	}
}
