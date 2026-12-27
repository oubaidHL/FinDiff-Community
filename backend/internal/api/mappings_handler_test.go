// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/auth"
)

func TestPathNameDecodesWhatABrowserEscapes(t *testing.T) {
	var got string
	r := chi.NewRouter()
	r.Put("/t/{tableName}", func(_ http.ResponseWriter, r *http.Request) { got = pathName(r, "tableName") })
	for escaped, want := range map[string]string{
		"public.accounts": "public.accounts",
		"ACCOUNTS%24HIST": "ACCOUNTS$HIST",
		"in%2Fout":        "in/out",
		"r%26d%20%2B%20x": "r&d + x",
		"pr%C3%AAts":      "prêts",
		"100%25":          "100%",
		"a%2524b%2Fc":     "a%24b/c",
		"%E6%97%A5%23%3F": "日#?",
	} {
		req := httptest.NewRequest(http.MethodPut, "/t/"+escaped, nil)
		got = "(no route)"
		r.ServeHTTP(httptest.NewRecorder(), req)
		if got != want {
			t.Errorf("%s: got %q, want %q", escaped, got, want)
		}
	}
	// a request built in Go escapes less than a browser and must give the same names
	got = ""
	req := httptest.NewRequest(http.MethodPut, (&url.URL{Path: "/t/ACCOUNTS$HIST"}).String(), nil)
	r.ServeHTTP(httptest.NewRecorder(), req)
	if got != "ACCOUNTS$HIST" {
		t.Errorf("got %q", got)
	}
}

func TestTheAddressesOfTablesAndColumnsTakeEveryName(t *testing.T) {
	ctx := context.Background()
	a := newTestApp(t)
	a.addUser("eda", auth.RoleEditor)
	eda := a.signIn("eda")
	db := a.monitor("sqlite", a.sqliteFile(`create table "ACCOUNTS$HIST/prêts"(id integer primary key, "TAUX$/%" real)`))
	put := func(address string) {
		t.Helper()
		if r := a.call(eda, "PUT", address, `{"business_label":"x"}`); r.status >= 300 {
			t.Fatalf("%s: %d %s", address, r.status, r.body)
		}
	}
	put("/api/databases/" + db + "/table-mappings/ACCOUNTS%24HIST%2Fpr%C3%AAts")
	tables, _ := a.store.ListTableMappings(ctx, db)
	if len(tables) != 1 || tables[0].RawTableName != "ACCOUNTS$HIST/prêts" {
		t.Fatalf("tables: %+v", tables)
	}
	put("/api/table-mappings/" + tables[0].ID + "/column-mappings/TAUX%24%2F%25")
	columns, _ := a.store.ListColumnMappings(ctx, tables[0].ID)
	if len(columns) != 1 || columns[0].RawColumnName != "TAUX$/%" {
		t.Fatalf("columns: %+v", columns)
	}
}
