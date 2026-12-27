// SPDX-License-Identifier: AGPL-3.0-only

package quality

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

func fp(v float64) *float64 { return &v }

type fixture struct {
	t    *testing.T
	svc  *Service
	st   *store.Store
	db   *sql.DB
	dbID string
	ctx  context.Context
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	box, _ := crypto.New(base64.StdEncoding.EncodeToString(key))
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	path := filepath.Join(t.TempDir(), "src.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// Column names chosen to trip naive SQL: reserved words, a write-looking word, mixed case.
	_, err = db.Exec(`
		create table "order"(id integer, email text, qty integer, "updated" text, price real, label text);
		insert into "order" values (1,'a@x',5,'t',10.5,'x'),(2,'a@x',7,'t',20,'y'),(3,'b@x',-3,'t',NULL,NULL),(4,NULL,NULL,'t',9999,NULL),(5,NULL,200,'t',1,'z'),(6,'b@x',50,'t',2,'z');`)
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := box.Encrypt(path)
	id, _ := st.CreateMonitoredDatabase(context.Background(), store.MonitoredDatabase{Name: "src", EngineType: "sqlite", ConnectionStringEncrypted: enc})
	return &fixture{t: t, svc: New(st, box), st: st, db: db, dbID: id, ctx: context.Background()}
}

func (f *fixture) rule(kind, table string, cols []string, min, max *float64) (string, error) {
	return f.svc.CreateRule(f.ctx, store.QualityRule{DatabaseID: f.dbID, Kind: kind, Table: table, Columns: cols, Min: min, Max: max})
}

func (f *fixture) result(id string) store.QualityRule {
	f.t.Helper()
	r, _ := f.st.GetQualityRule(f.ctx, id)
	return *r
}

func TestRulesProduceTheRightCounts(t *testing.T) {
	f := newFixture(t)
	uniq, err := f.rule(KindUnique, "order", []string{"EMAIL"}, nil, nil) // column case is canonicalised
	if err != nil {
		t.Fatal(err)
	}
	nn, _ := f.rule(KindNotNull, "order", []string{"label"}, nil, nil)
	rng, _ := f.rule(KindRange, "order", []string{"qty"}, fp(0), fp(100))
	minOnly, _ := f.rule(KindRange, "order", []string{"price"}, fp(5), nil)
	clean, _ := f.rule(KindUnique, "order", []string{"id"}, nil, nil)
	composite, _ := f.rule(KindUnique, "order", []string{"email", "qty"}, nil, nil)
	reserved, _ := f.rule(KindNotNull, "order", []string{"updated"}, nil, nil) // a word the write-guard dislikes, quoted

	rules, err := f.svc.RunAll(f.ctx, f.dbID)
	if err != nil || len(rules) != 7 {
		t.Fatalf("run: %v (%d rules)", err, len(rules))
	}
	want := map[string]struct {
		status string
		count  int64
	}{
		uniq:      {StatusFail, 2}, // a@x twice and b@x twice; the two NULL emails are NOT duplicates
		nn:        {StatusFail, 2}, // rows 3 and 4 have no label
		rng:       {StatusFail, 2}, // -3 and 200; the NULL qty is not "out of range"
		minOnly:   {StatusFail, 2}, // price < 5: rows 5 (1) and 6 (2); the NULL price is not out of range
		clean:     {StatusPass, 0},
		composite: {StatusPass, 0}, // (a@x,5) (a@x,7) (b@x,-3) (b@x,50) are all distinct
		reserved:  {StatusPass, 0},
	}
	for id, w := range want {
		got := f.result(id)
		if got.LastStatus != w.status || got.LastCount != w.count {
			t.Errorf("%s: got %s/%d want %s/%d (err %q)", got.Name, got.LastStatus, got.LastCount, w.status, w.count, got.LastError)
		}
	}
	if f.result(uniq).Name == "" || f.result(uniq).Columns[0] != "email" {
		t.Fatalf("name/columns not canonicalised: %+v", f.result(uniq))
	}
}

func TestValidationRejectsBadRules(t *testing.T) {
	f := newFixture(t)
	bad := map[string]store.QualityRule{
		"unknown table":      {Kind: KindNotNull, Table: "nope", Columns: []string{"id"}},
		"unknown column":     {Kind: KindNotNull, Table: "order", Columns: []string{"nope"}},
		"injection in table": {Kind: KindNotNull, Table: `order"; drop table "order"; --`, Columns: []string{"id"}},
		"injection in col":   {Kind: KindNotNull, Table: "order", Columns: []string{`id" is null or 1=1 --`}},
		"no columns":         {Kind: KindUnique, Table: "order"},
		"two cols not_null":  {Kind: KindNotNull, Table: "order", Columns: []string{"id", "qty"}},
		"duplicate column":   {Kind: KindUnique, Table: "order", Columns: []string{"id", "ID"}},
		"bad kind":           {Kind: "regex", Table: "order", Columns: []string{"id"}},
		"range w/o bounds":   {Kind: KindRange, Table: "order", Columns: []string{"qty"}},
		"min > max":          {Kind: KindRange, Table: "order", Columns: []string{"qty"}, Min: fp(10), Max: fp(1)},
		"range on text":      {Kind: KindRange, Table: "order", Columns: []string{"email"}, Min: fp(0)},
		"NaN bound":          {Kind: KindRange, Table: "order", Columns: []string{"qty"}, Min: func() *float64 { v := 0.0; v = v / v; return &v }()},
	}
	for name, r := range bad {
		r.DatabaseID = f.dbID
		if _, err := f.svc.CreateRule(f.ctx, r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// the table is still there and intact after the injection attempts
	var n int
	if err := f.db.QueryRow(`select count(*) from "order"`).Scan(&n); err != nil || n != 6 {
		t.Fatalf("source damaged: %v %d", err, n)
	}
}

func TestRuleThatCannotRunIsAnErrorNotAPass(t *testing.T) {
	f := newFixture(t)
	id, _ := f.rule(KindNotNull, "order", []string{"label"}, nil, nil)
	f.db.Exec(`drop table "order"`)
	if _, err := f.svc.RunAll(f.ctx, f.dbID); err != nil {
		t.Fatal(err)
	}
	r := f.result(id)
	if r.LastStatus != StatusError || !strings.Contains(r.LastError, "order") {
		t.Fatalf("got %+v", r)
	}
}

func TestRulesDoNotReachOutsideTheTableList(t *testing.T) {
	f := newFixture(t)
	id, _ := f.rule(KindNotNull, "order", []string{"label"}, nil, nil)
	// Such as after the connection was changed to another database.
	if _, err := f.st.DB().Exec(`update quality_rules set table_name = 'sqlite_master', columns_json = '["name"]' where id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RunAll(f.ctx, f.dbID); err != nil {
		t.Fatal(err)
	}
	if r := f.result(id); r.LastStatus != StatusError || !strings.Contains(r.LastError, "does not exist in this database") {
		t.Fatalf("got %+v", r)
	}
}

func TestDisabledRulesAreSkipped(t *testing.T) {
	f := newFixture(t)
	id, _ := f.rule(KindNotNull, "order", []string{"label"}, nil, nil)
	f.st.SetQualityRuleEnabled(f.ctx, id, false)
	f.svc.RunAll(f.ctx, f.dbID)
	if r := f.result(id); r.LastStatus != "PENDING" {
		t.Fatalf("disabled rule ran: %+v", r)
	}
}

func TestEveryEngineAdapterImplementsTheChecker(t *testing.T) {
	// compile-time guarantees live in each adapter's quality.go; this guards the registry path too
	f := newFixture(t)
	a, err := f.svc.open(f.ctx, f.dbID)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, ok := a.(interface {
		CountNulls(context.Context, string, string) (int64, error)
	}); !ok {
		t.Fatal("adapter lacks the quality methods")
	}
}
