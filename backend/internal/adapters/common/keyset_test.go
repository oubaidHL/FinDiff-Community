// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"fmt"
	"testing"
)

func quoteTest(s string) string      { return `"` + s + `"` }
func placeholderDollar(i int) string { return fmt.Sprintf("$%d", i) }
func placeholderQuestion(int) string { return "?" }

func TestBuildKeysetClauseFirstPage(t *testing.T) {
	clause, args := BuildKeysetClause([]string{"id"}, nil, quoteTest, placeholderQuestion)
	if clause != "" || args != nil {
		t.Fatalf("expected empty clause/args for first page, got %q, %v", clause, args)
	}
}

func TestBuildKeysetClauseSingleColumn(t *testing.T) {
	clause, args := BuildKeysetClause([]string{"id"}, Positions(map[string]interface{}{"id": 42}), quoteTest, placeholderDollar)
	wantClause := `("id" > $1)`
	if clause != wantClause {
		t.Fatalf("clause = %q, want %q", clause, wantClause)
	}
	if len(args) != 1 || args[0] != 42 {
		t.Fatalf("args = %v, want [42]", args)
	}
}

func TestBuildKeysetClauseCompositeColumn(t *testing.T) {
	pk := []string{"tenant_id", "row_id"}
	after := Positions(map[string]interface{}{"tenant_id": "T1", "row_id": 100})
	clause, args := BuildKeysetClause(pk, after, quoteTest, placeholderDollar)

	wantClause := `("tenant_id" > $1) OR ("tenant_id" = $2 AND "row_id" > $3)`
	if clause != wantClause {
		t.Fatalf("clause = %q, want %q", clause, wantClause)
	}
	wantArgs := []interface{}{"T1", "T1", 100}
	if len(args) != len(wantArgs) {
		t.Fatalf("args = %v, want %v", args, wantArgs)
	}
	for i := range wantArgs {
		if args[i] != wantArgs[i] {
			t.Fatalf("args[%d] = %v, want %v", i, args[i], wantArgs[i])
		}
	}
}

func TestBuildKeysetClauseThreeColumnQuestionMark(t *testing.T) {
	pk := []string{"a", "b", "c"}
	after := Positions(map[string]interface{}{"a": 1, "b": 2, "c": 3})
	clause, args := BuildKeysetClause(pk, after, quoteTest, placeholderQuestion)

	wantClause := `("a" > ?) OR ("a" = ? AND "b" > ?) OR ("a" = ? AND "b" = ? AND "c" > ?)`
	if clause != wantClause {
		t.Fatalf("clause = %q, want %q", clause, wantClause)
	}
	wantArgs := []interface{}{1, 1, 2, 1, 2, 3}
	if len(args) != len(wantArgs) {
		t.Fatalf("len(args) = %d, want %d (%v)", len(args), len(wantArgs), args)
	}
	for i := range wantArgs {
		if args[i] != wantArgs[i] {
			t.Fatalf("args[%d] = %v, want %v", i, args[i], wantArgs[i])
		}
	}
}

func TestOrderByClause(t *testing.T) {
	got := OrderByClause([]string{"a", "b"}, quoteTest)
	want := `"a", "b"`
	if got != want {
		t.Fatalf("OrderByClause = %q, want %q", got, want)
	}
}

func TestBuildKeysetClauseWithTheRuleOfTheColumn(t *testing.T) {
	after := map[string]Position{
		"a": {After: `"a" IN (3, 4)`, Same: `"a" = 2`},
		"b": {Value: "x", Bind: "CAST(%s AS VARCHAR(9))"},
		"c": {},
	}
	clause, args := BuildKeysetClause([]string{"a", "b", "c"}, after, quoteTest, placeholderDollar)
	want := `("a" IN (3, 4)) OR ("a" = 2 AND "b" > CAST($1 AS VARCHAR(9))) OR ("a" = 2 AND "b" = CAST($2 AS VARCHAR(9)) AND "c" IS NOT NULL)`
	if clause != want || len(args) != 2 {
		t.Fatalf("%s, %v", clause, args)
	}
}
