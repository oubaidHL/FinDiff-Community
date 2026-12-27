// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/networkini/findiff/backend/internal/readonly"
)

func countQuery(ctx context.Context, db *sql.DB, query string) (int64, error) {
	if err := readonly.Check(query); err != nil {
		return 0, err
	}
	var n int64
	if err := db.QueryRowContext(ctx, query).Scan(&n); err != nil {
		return 0, fmt.Errorf("running quality check: %w", err)
	}
	return n, nil
}

func quoteAll(cols []string, quote func(string) string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = quote(c)
	}
	return strings.Join(q, ", ")
}

// CountDuplicateKeys: the derived table is aliased without AS, which every engine
// accepts (Oracle rejects "AS" before a table alias; MSSQL/Postgres/MySQL require an alias).
// NULL keys are ignored: two NULLs are not a duplicate under SQL's uniqueness rules.
func CountDuplicateKeys(ctx context.Context, db *sql.DB, quote func(string) string, table string, cols []string) (int64, error) {
	if len(cols) == 0 {
		return 0, fmt.Errorf("at least one column is required")
	}
	notNull := make([]string, len(cols))
	for i, c := range cols {
		notNull[i] = quote(c) + " IS NOT NULL"
	}
	q := fmt.Sprintf("SELECT COUNT(*) FROM (SELECT %s FROM %s WHERE %s GROUP BY %s HAVING COUNT(*) > 1) d",
		quoteAll(cols, quote), quote(table), strings.Join(notNull, " AND "), quoteAll(cols, quote))
	return countQuery(ctx, db, q)
}

func CountNulls(ctx context.Context, db *sql.DB, quote func(string) string, table, col string) (int64, error) {
	return countQuery(ctx, db, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s IS NULL", quote(table), quote(col)))
}

// CountOutOfRange inlines the bounds as numeric literals (formatted by strconv, so
// nothing user-typed reaches the SQL text); NaN and infinities are rejected.
func CountOutOfRange(ctx context.Context, db *sql.DB, quote func(string) string, table, col string, min, max *float64) (int64, error) {
	var conds []string
	for _, b := range []struct {
		op string
		v  *float64
	}{{"<", min}, {">", max}} {
		if b.v == nil {
			continue
		}
		if math.IsNaN(*b.v) || math.IsInf(*b.v, 0) {
			return 0, fmt.Errorf("range bounds must be finite numbers")
		}
		conds = append(conds, fmt.Sprintf("%s %s %s", quote(col), b.op, strconv.FormatFloat(*b.v, 'f', -1, 64)))
	}
	if len(conds) == 0 {
		return 0, fmt.Errorf("give a minimum, a maximum or both")
	}
	return countQuery(ctx, db, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s", quote(table), strings.Join(conds, " OR ")))
}

// MaxValue returns the largest value of a column, nil when the table is empty.
func MaxValue(ctx context.Context, db *sql.DB, quote func(string) string, table, col string) (interface{}, error) {
	q := fmt.Sprintf("SELECT MAX(%s) FROM %s", quote(col), quote(table))
	if err := readonly.Check(q); err != nil {
		return nil, err
	}
	var v interface{}
	if err := db.QueryRowContext(ctx, q).Scan(&v); err != nil {
		return nil, fmt.Errorf("reading the newest %s of %s: %w", col, table, err)
	}
	return v, nil
}
