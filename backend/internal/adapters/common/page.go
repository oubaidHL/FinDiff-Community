// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"errors"
	"fmt"

	"github.com/networkini/findiff/backend/internal/readonly"
)

// ErrNoPrimaryKey is returned by FetchRowsPage when asked to paginate a
// table with no primary key — keyset pagination has nothing to seek on.
// Callers (diffengine) fall back to the older full-fetch path for these
// tables, which is only safe for tables expected to stay small (a no-PK
// table can't prove row identity across snapshots either way — see
// common.RowKey's no-PK fallback).
var ErrNoPrimaryKey = errors.New("keyset pagination requires a primary key")

// FetchRowsPage runs one page of a keyset-paginated "SELECT * FROM table"
// scan ordered by pkColumns ascending. limitSuffix is the engine's own
// row-limiting clause text (e.g. "LIMIT 5000", "FETCH FIRST 5000 ROWS
// ONLY", "OFFSET 0 ROWS FETCH NEXT 5000 ROWS ONLY") appended after ORDER
// BY — it varies enough across engines (and, for MSSQL, requires OFFSET 0
// preceding it) that callers build it themselves rather than this helper
// guessing wrong.
func FetchRowsPage(ctx context.Context, db Queryer, quotedTable string, pkColumns []string, after map[string]Position, quoteIdent func(string) string, placeholder func(int) string, limitSuffix string) ([]map[string]interface{}, error) {
	return FetchRowsPageSelect(ctx, db, "*", quotedTable, pkColumns, after, quoteIdent, placeholder, limitSuffix)
}

// FetchRowsPageSelect is FetchRowsPage with the engine's own select list.
func FetchRowsPageSelect(ctx context.Context, db Queryer, selectList, quotedTable string, pkColumns []string, after map[string]Position, quoteIdent func(string) string, placeholder func(int) string, limitSuffix string) ([]map[string]interface{}, error) {
	if len(pkColumns) == 0 {
		return nil, ErrNoPrimaryKey
	}

	clause, args := BuildKeysetClause(pkColumns, after, quoteIdent, placeholder)
	query := fmt.Sprintf("SELECT %s FROM %s", selectList, quotedTable)
	if clause != "" {
		query += " WHERE " + clause
	}
	query += " ORDER BY " + OrderByClause(pkColumns, quoteIdent) + " " + limitSuffix

	if err := readonly.Check(query); err != nil {
		return nil, err
	}

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("fetching page of %s: %w", quotedTable, err)
	}
	defer rows.Close()

	result, err := ScanRows(rows)
	if err != nil {
		return nil, err
	}
	if result == nil {
		result = make([]map[string]interface{}, 0)
	}
	return result, nil
}
