// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"reflect"
	"testing"

	"github.com/networkini/findiff/backend/internal/readonly"
)

func mustParse(t *testing.T, line string) *walChange {
	t.Helper()
	c, err := parseWalLine(line)
	if err != nil {
		t.Fatalf("%q: %v", line, err)
	}
	return c
}

func TestParseInsertUpdateDelete(t *testing.T) {
	c := mustParse(t, `table public.loans: INSERT: id[integer]:1 client[text]:'Zoë ''Z'' O''Neil: x' amount[numeric]:12.50 note[text]:null ok[boolean]:true`)
	if c.Table != "public.loans" || c.Op != "INSERT" {
		t.Fatalf("%+v", c)
	}
	want := map[string]walValue{
		"id":     {Type: "integer", Raw: "1"},
		"client": {Type: "text", Raw: `Zoë 'Z' O'Neil: x`},
		"amount": {Type: "numeric", Raw: "12.50"},
		"note":   {Type: "text", Null: true},
		"ok":     {Type: "boolean", Raw: "true"},
	}
	if !reflect.DeepEqual(c.NewTuple, want) {
		t.Fatalf("got %#v", c.NewTuple)
	}

	c = mustParse(t, `table public.loans: UPDATE: old-key: id[integer]:1 new-tuple: id[integer]:2 note[text]:'x'`)
	if c.OldKey["id"].Raw != "1" || c.NewTuple["id"].Raw != "2" || c.NewTuple["note"].Raw != "x" {
		t.Fatalf("pk-changing update: %+v", c)
	}
	c = mustParse(t, `table public.loans: UPDATE: id[integer]:1 note[text]:'y'`)
	if c.OldKey != nil || c.NewTuple["id"].Raw != "1" {
		t.Fatalf("plain update: %+v", c)
	}
	c = mustParse(t, `table public.loans: DELETE: id[integer]:7`)
	if c.Op != "DELETE" || c.OldKey["id"].Raw != "7" || c.NoTuple {
		t.Fatalf("%+v", c)
	}
	c = mustParse(t, `table public.loans: DELETE: (no-tuple-data)`)
	if !c.NoTuple {
		t.Fatalf("%+v", c)
	}
	if c = mustParse(t, `table public.loans: TRUNCATE: (no-flags)`); c.Op != "TRUNCATE" {
		t.Fatalf("%+v", c)
	}
}

func TestParseAwkwardNamesAndTypes(t *testing.T) {
	c := mustParse(t, `table "Sales Data"."Order Lines": INSERT: "Line ID"[bigint]:42 tags[integer[]]:'{1,2}' at[timestamp without time zone]:'2026-03-04 05:06:07.123456' big[text]:unchanged-toast-datum`)
	if c.Table != "Sales Data.Order Lines" {
		t.Fatalf("table %q", c.Table)
	}
	if c.NewTuple["Line ID"].Raw != "42" || c.NewTuple["Line ID"].Type != "bigint" {
		t.Fatalf("%+v", c.NewTuple)
	}
	if c.NewTuple["tags"].Type != "integer[]" || c.NewTuple["tags"].Raw != "{1,2}" {
		t.Fatalf("array: %+v", c.NewTuple["tags"])
	}
	if c.NewTuple["at"].Type != "timestamp without time zone" || c.NewTuple["at"].Raw != "2026-03-04 05:06:07.123456" {
		t.Fatalf("timestamp: %+v", c.NewTuple["at"])
	}
	if !c.NewTuple["big"].Unchanged {
		t.Fatalf("toast: %+v", c.NewTuple["big"])
	}
	// a quote inside a quoted identifier
	if c = mustParse(t, `table public."we""ird": DELETE: id[integer]:1`); c.Table != `public.we"ird` {
		t.Fatalf("table %q", c.Table)
	}
	// a value that looks like the next column must stay inside its quotes
	c = mustParse(t, `table public.t: INSERT: a[text]:'x b[integer]:9 c' b[integer]:1`)
	if c.NewTuple["a"].Raw != "x b[integer]:9 c" || c.NewTuple["b"].Raw != "1" || len(c.NewTuple) != 2 {
		t.Fatalf("%+v", c.NewTuple)
	}
}

func TestParseRejectsWhatItCannotUnderstand(t *testing.T) {
	for _, line := range []string{"BEGIN 748", "COMMIT 748", ""} {
		if _, err := parseWalLine(line); err != errNotAChange {
			t.Errorf("%q: %v", line, err)
		}
	}
	bad := []string{
		`table public.t: FROBNICATE: id[integer]:1`,
		`table public.t INSERT: id[integer]:1`,
		`table public.t: INSERT: id[integer]:'unterminated`,
		`table public.t: INSERT: id:1`,
		`table public.t: INSERT: id[integer`,
		`table : INSERT: id[integer]:1`,
		`table public: INSERT: id[integer]:1`,
		`table public."open: INSERT: id[integer]:1`,
		`table public.t: UPDATE: old-key: id[integer]:1`,
	}
	for _, line := range bad {
		if c, err := parseWalLine(line); err == nil {
			t.Errorf("%q was accepted: %+v", line, c)
		}
	}
}

func TestLSNRoundTrip(t *testing.T) {
	for _, s := range []string{"0/0", "0/16B3748", "16/B374D848", "FFFFFFFF/FFFFFFFF"[:0] + "7FFFFFFF/FFFFFFFF"} {
		n, err := parseLSN(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if got := formatLSN(n); got != s {
			t.Errorf("%s -> %d -> %s", s, n, got)
		}
	}
	a, _ := parseLSN("1/0")
	b, _ := parseLSN("0/FFFFFFFF")
	if !(a > b) {
		t.Error("ordering across the high word is wrong")
	}
	for _, bad := range []string{"", "abc", "1/", "/1", "G/1", "1/2/3"} {
		if _, err := parseLSN(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestKeyValueOnlyAcceptsExactlyMappableTypes(t *testing.T) {
	if v, err := keyValue(walValue{Type: "bigint", Raw: "9007199254740993"}); err != nil || v != int64(9007199254740993) {
		t.Fatalf("%v %v", v, err)
	}
	if v, err := keyValue(walValue{Type: "uuid", Raw: "550e8400-e29b-41d4-a716-446655440000"}); err != nil || v != "550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("%v %v", v, err)
	}
	for _, bad := range []walValue{
		{Type: "numeric", Raw: "1.0"}, {Type: "timestamp without time zone", Raw: "x"}, {Type: "boolean", Raw: "true"},
		{Type: "integer", Null: true}, {Type: "text", Unchanged: true}, {Type: "integer", Raw: "abc"},
	} {
		if _, err := keyValue(bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func readonlyCheck(q string) error { return readonly.Check(q) }
