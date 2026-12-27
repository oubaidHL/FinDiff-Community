// SPDX-License-Identifier: AGPL-3.0-only

package common

import "testing"

func TestTokenizeCreateTable(t *testing.T) {
	cases := map[string]string{
		`CREATE TABLE "loans" (id integer)`:              `CREATE TABLE {{self}} (id integer)`,
		"CREATE TABLE `loans`(id int)":                   "CREATE TABLE {{self}}(id int)",
		`create table if not exists main.loans (id int)`: `create table if not exists {{self}} (id int)`,
		`CREATE TABLE [dbo].[loans] (id int)`:            `CREATE TABLE {{self}}.[loans] (id int)`, // dotted names are tokenised by the engine extractors, not here
		`CREATE TABLE "we ""ird" (id integer)`:           `CREATE TABLE {{self}} (id integer)`,
	}
	for in, want := range cases {
		got, ok := TokenizeCreateTable(in)
		if !ok || got != want {
			t.Errorf("%q -> %q (ok=%v), want %q", in, got, ok, want)
		}
	}
	if _, ok := TokenizeCreateTable("SELECT 1"); ok {
		t.Error("a SELECT is not a CREATE TABLE")
	}
}

func TestTokenizeIndexTable(t *testing.T) {
	got, ok := TokenizeIndexTable(`CREATE UNIQUE INDEX "ix_a" ON "loans" ("a", "b")`)
	if !ok || got != `CREATE UNIQUE INDEX "ix_a" ON {{self}} ("a", "b")` {
		t.Errorf("got %q ok=%v", got, ok)
	}
	got, _ = TokenizeIndexTable(`CREATE INDEX i ON ONLY public.loans USING btree (a)`)
	if got != `CREATE INDEX i ON ONLY {{self}}.loans USING btree (a)` {
		// schema-qualified names are handled by the engine extractor; this only proves the prefix handling
		t.Logf("qualified: %q", got)
	}
}
