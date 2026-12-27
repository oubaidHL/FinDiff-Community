// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/dumpfmt"
	"github.com/networkini/findiff/backend/internal/store"
)

func testAnon(t *testing.T, rules ...Rule) *Anonymizer {
	t.Helper()
	a, err := NewAnonymizer(rules, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestIntegerHashIsABijectionPerDigitCount(t *testing.T) {
	a := testAnon(t)
	seen := map[int64]int64{}
	for n := int64(0); n < 20000; n++ {
		out := a.hash(n).(int64)
		if prev, dup := seen[out]; dup {
			t.Fatalf("%d and %d both map to %d", prev, n, out)
		}
		seen[out] = n
		if digitCount(uint64(out)) != digitCount(uint64(n)) {
			t.Fatalf("%d -> %d changed the digit count", n, out)
		}
	}
	if a.hash(int64(42)) != a.hash(int64(42)) {
		t.Fatal("not deterministic")
	}
	if x := a.hash(int32(2000000000)).(int32); x <= 0 {
		t.Fatalf("int32 overflowed: %d", x)
	}
	if x := a.hash(int16(30000)).(int16); x <= 0 {
		t.Fatalf("int16 overflowed: %d", x)
	}
	if a.hash(int64(-77)).(int64) >= 0 {
		t.Fatal("sign must be kept")
	}
}

func TestHashKeepsShapeAndFits(t *testing.T) {
	a := testAnon(t)
	if s := a.hash("ab").(string); len(s) != 2 {
		t.Fatalf("short string grew: %q", s)
	}
	if s := a.hash(strings.Repeat("x", 500)).(string); len(s) != 32 {
		t.Fatalf("long string = %d chars", len(s))
	}
	if s := a.hash("12.50").(string); len(s) != 5 || s[2] != '.' {
		t.Fatalf("numeric text lost its shape: %q", s)
	}
	if a.hash("alice") != a.hash("alice") || a.hash("alice") == a.hash("bob") {
		t.Fatal("hash must be stable per value and differ between values")
	}
	d := time.Date(1990, 5, 17, 0, 0, 0, 0, time.UTC)
	if got := a.hash(d).(time.Time); got.Equal(d) || got.Sub(d).Abs() > 366*24*time.Hour {
		t.Fatalf("date shift %v", got)
	}
	// another export (another salt) must not give the same pseudonym
	b, _ := NewAnonymizer(nil, []byte("another-salt-another-salt-xxxxxx"))
	if a.hash("alice") == b.hash("alice") {
		t.Fatal("salt has no effect")
	}
}

func TestFakeKindsFitTheOriginal(t *testing.T) {
	a := testAnon(t)
	if e := a.fake("john.smith@corporate.com", "email"); !strings.HasSuffix(e, "@example.com") || strings.Contains(e, "john") {
		t.Fatalf("email %q", e)
	}
	if e := a.fake("a@b.cd", "email"); len(e) > 6 {
		t.Fatalf("fake longer than the column allowed: %q", e)
	}
	if a.fake("Jane", "name") != a.fake("Jane", "name") {
		t.Fatal("fake must be deterministic")
	}
	if i := a.fake("MA6400000000000000000001", "iban"); len(i) != 24 || !strings.HasPrefix(i, "FR76") {
		t.Fatalf("iban %q", i)
	}
	if p := a.fake("+212 600 000 000", "phone"); !strings.HasPrefix(p, "+1555") {
		t.Fatalf("phone %q", p)
	}
}

func TestRuleMatchingAndKeyProtection(t *testing.T) {
	cols := []dumpfmt.Column{{Name: "id", PK: true}, {Name: "Email"}, {Name: "notes"}, {Name: "client_id"}}
	a := testAnon(t,
		Rule{Column: "notes", Action: ActionKeep},
		Rule{Table: "clients", Column: "email", Action: ActionFake, Kind: "email"},
		Rule{Column: "*", Action: ActionNull},
	)
	// the broad null rule would hit the primary key
	if _, err := a.ForTable("public.clients", cols); err == nil || !strings.Contains(err.Error(), "primary key") {
		t.Fatalf("expected a primary-key refusal, got %v", err)
	}
	cols[0].PK = false
	ta, err := a.ForTable("public.clients", cols)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range ta.Plan {
		got[p.Name] = p.Action
	}
	if got["Email"] != ActionFake || got["notes"] != ActionKeep || got["id"] != ActionNull {
		t.Fatalf("plan %v", got)
	}
	vals := []any{int64(1), "x@y.zz", "free text", nil}
	ta.Apply(vals)
	if vals[0] != nil || vals[2] != "free text" || vals[3] != nil {
		t.Fatalf("applied %v", vals)
	}
	other, _ := a.ForTable("orders", []dumpfmt.Column{{Name: "email"}})
	if other.Plan[0].Action != ActionNull {
		t.Fatalf("table pattern must not leak to other tables first: %v", other.Plan)
	}
}

func TestValidateRules(t *testing.T) {
	for name, r := range map[string]Rule{
		"no column":    {Action: ActionNull},
		"bad action":   {Column: "a", Action: "encrypt"},
		"fixed empty":  {Column: "a", Action: ActionFixed},
		"fake no kind": {Column: "a", Action: ActionFake},
		"bad glob":     {Column: "[", Action: ActionHash},
	} {
		if ValidateRules([]Rule{r}) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := ValidateRules([]Rule{{Column: "a,b", Action: ActionMask, Keep: 4}}); err != nil {
		t.Fatal(err)
	}
}

func TestMask(t *testing.T) {
	if maskString("4111111111111111", 4) != "************1111" {
		t.Fatal(maskString("4111111111111111", 4))
	}
	if maskString("abc", 4) != "***" {
		t.Fatal("a value shorter than the kept tail must not leak whole")
	}
}

func TestAnonymizedExportNeverContainsTheOriginals(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 50, 40)
	dstID, dstPath := e.sqliteDB("dst", true, true)

	id, err := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: srcID, CreatedBy: "test", Options: ExportOptions{Anonymize: &AnonymizeOptions{Rules: []Rule{
		{Table: "clients", Column: "name", Action: ActionFake, Kind: "name"},
		{Table: "clients", Column: "id", Action: ActionHash},
		{Table: "loans", Column: "client_id", Action: ActionHash}, // same salt: still points at the same client
		{Table: "clients", Column: "photo", Action: ActionNull},
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	exp := e.wait(id)
	if exp.Status != store.DumpSucceeded {
		t.Fatalf("export: %s %s\n%s", exp.Status, exp.Error, logsOf(e, id))
	}
	if !strings.Contains(logsOf(e, id), "anonymised columns: id→hash, name→fake") {
		t.Fatalf("log does not say what was hidden:\n%s", logsOf(e, id))
	}
	imp := e.importInto(dstID, exp, ImportOptions{Mode: ModeReplace})
	if imp.Status != store.DumpSucceeded {
		t.Fatalf("import: %s %s\n%s", imp.Status, imp.Error, logsOf(e, imp.ID))
	}

	db, _ := sql.Open("sqlite", dstPath)
	defer db.Close()
	var orig int
	if err := db.QueryRow(`select count(*) from clients where name like '%Zoë%' or photo is not null`).Scan(&orig); err != nil || orig != 0 {
		t.Fatalf("%d clients still carry original data (err %v)", orig, err)
	}
	var n, orphans int
	db.QueryRow(`select count(*) from clients`).Scan(&n)
	db.QueryRow(`select count(*) from loans where client_id not in (select id from clients)`).Scan(&orphans)
	if n != 50 || orphans != 0 {
		t.Fatalf("clients=%d, loans pointing at nothing=%d: the keys no longer line up", n, orphans)
	}
	sdb, _ := sql.Open("sqlite", srcPath)
	defer sdb.Close()
	var srcLoans, dstLoans float64
	sdb.QueryRow(`select sum(amount) from loans`).Scan(&srcLoans)
	db.QueryRow(`select sum(amount) from loans`).Scan(&dstLoans)
	if srcLoans != dstLoans {
		t.Fatalf("untouched columns changed: %v vs %v", srcLoans, dstLoans)
	}

	// the stored dump says it is anonymised
	_, hdr, err := e.svc.readPlan(e.ctx, exp)
	if err != nil || !hdr.Anonymized {
		t.Fatalf("header %+v (err %v)", hdr, err)
	}
}

func TestAnonymizeWithoutRulesIsRefusedUpFront(t *testing.T) {
	e := newEnv(t)
	srcID, _ := e.sqliteDB("src", true, false)
	if _, err := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: srcID, Options: ExportOptions{Anonymize: &AnonymizeOptions{}}}); err == nil {
		t.Fatal("an anonymised export with no rule must not silently export everything")
	}
	if _, err := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: srcID, Options: ExportOptions{Anonymize: &AnonymizeOptions{TemplateID: "missing"}}}); err == nil {
		t.Fatal("unknown template accepted")
	}
}

func TestBuiltinPersonalDataTemplate(t *testing.T) {
	b := BuiltinTemplates()[0]
	if err := ValidateRules(b.Rules); err != nil {
		t.Fatal(err)
	}
	a := testAnon(t, b.Rules...)
	ta, err := a.ForTable("public.users", []dumpfmt.Column{{Name: "id", PK: true}, {Name: "email"}, {Name: "password_hash"}, {Name: "phone_number"}, {Name: "created_at"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range ta.Plan {
		got[p.Name] = p.Action
	}
	if got["email"] != ActionFake || got["password_hash"] != ActionHash || got["phone_number"] != ActionFake || got["id"] != ActionKeep || got["created_at"] != ActionKeep {
		t.Fatalf("builtin plan %v", got)
	}
}
