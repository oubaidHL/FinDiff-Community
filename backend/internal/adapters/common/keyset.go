// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"errors"
	"strings"
)

// ErrKeyNotPageable is returned for a table whose key has a column of a type for which it is not
// known that the database sorts and compares it by the same rule. Such a table is read in one go
// (adapters.WholeReader), because pages could skip rows without any error.
var ErrKeyNotPageable = errors.New("this table cannot be read page by page: the type of a key column is not one FinDiff can continue from")

// Position is where the last page ended in one key column. The comparison with it must use the rule
// by which the database sorts the column, or rows between two pages are skipped or read twice. So
// each engine says how to send the value (as the column's own type, not as the type the driver
// picks) or writes the two conditions itself.
type Position struct {
	Value any
	// Bind is put around the bind variable, for example "CAST(%s AS DATETIME)". Empty: as it is.
	Bind string
	// After and Same are complete conditions to use instead of "column > value" and "column =
	// value"; then Value is not sent.
	After, Same string
}

// BuildKeysetClause builds a "seek method" WHERE predicate for keyset
// (cursor) pagination: WHERE (a > ?) OR (a = ? AND b > ?) OR (a = ? AND b = ?
// AND c > ?) — the expanded OR-chain form, not a row-value constructor
// ((a,b) > (x,y)), because MSSQL doesn't support row-value comparison but
// every engine supports plain boolean AND/OR. This is what makes pagination
// over a multi-billion-row table cost the same for page 1,000,000 as page 1:
// unlike OFFSET, the database can seek straight to the predicate via the
// primary key index instead of scanning and discarding every prior row.
//
// after is nil for the first page (returns an empty clause and no args).
// quoteIdent and placeholder let each engine supply its own identifier
// quoting and bind-parameter syntax (Postgres $N, MySQL/SQLite ?, MSSQL
// @pN, Oracle :N — verified empirically against live containers, since
// getting this wrong silently breaks every engine but SQLite/MySQL).
// placeholder is called with a 1-based index matching the position of the
// corresponding value in the returned args slice.
func BuildKeysetClause(pkColumns []string, after map[string]Position, quoteIdent func(string) string, placeholder func(argIndex int) string) (clause string, args []interface{}) {
	if len(after) == 0 || len(pkColumns) == 0 {
		return "", nil
	}
	condition := func(column, operator, own string) string {
		if own != "" {
			return own
		}
		p := after[column]
		args = append(args, p.Value)
		value := placeholder(len(args))
		if p.Bind != "" {
			value = strings.Replace(p.Bind, "%s", value, 1)
		}
		return quoteIdent(column) + operator + value
	}
	// Only SQLite allows an empty key value, and it sorts it first.
	for _, c := range pkColumns {
		if p := after[c]; p.Value == nil && p.After == "" {
			p.After, p.Same = quoteIdent(c)+" IS NOT NULL", quoteIdent(c)+" IS NULL"
			after[c] = p
		}
	}

	var terms []string
	for i, last := range pkColumns {
		var parts []string
		for _, c := range pkColumns[:i] {
			parts = append(parts, condition(c, " = ", after[c].Same))
		}
		parts = append(parts, condition(last, " > ", after[last].After))
		terms = append(terms, "("+strings.Join(parts, " AND ")+")")
	}
	return strings.Join(terms, " OR "), args
}

// Positions takes the last row of a page as it is, for engines that compare every value correctly
// in the type the driver returned it in.
func Positions(after map[string]interface{}) map[string]Position {
	out := make(map[string]Position, len(after))
	for c, v := range after {
		out[c] = Position{Value: v}
	}
	return out
}

// OrderByClause renders "ORDER BY q(c1), q(c2), ..." for the given primary
// key columns — every paginated fetch must order by exactly the columns
// BuildKeysetClause seeks on, or the two get out of sync and pagination
// silently skips or repeats rows.
func OrderByClause(pkColumns []string, quoteIdent func(string) string) string {
	quoted := make([]string, len(pkColumns))
	for i, c := range pkColumns {
		quoted[i] = quoteIdent(c)
	}
	return strings.Join(quoted, ", ")
}
