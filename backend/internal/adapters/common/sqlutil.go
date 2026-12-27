// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/networkini/findiff/backend/internal/readonly"
)

// ScanRows drains a *sql.Rows into a slice of column-name -> value maps.
// Uses sql.RawBytes-compatible interface{} scanning so it works generically
// across every driver without engine-specific column typing.
func ScanRows(rows *sql.Rows) ([]map[string]interface{}, error) {
	return scanUpTo(rows, math.MaxInt)
}

func scanUpTo(rows *sql.Rows, limit int) ([]map[string]interface{}, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("reading columns: %w", err)
	}

	var result []map[string]interface{}
	for len(result) < limit && rows.Next() {
		values := make([]interface{}, len(cols))
		ptrs := make([]interface{}, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, fmt.Errorf("scanning row: %w", err)
		}

		row := make(map[string]interface{}, len(cols))
		for i, col := range cols {
			row[col] = values[i]
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating rows: %w", err)
	}

	return result, nil
}

// Queryer is *sql.DB, or an engine's wrapper around it.
type Queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// FetchAllRows runs "SELECT * FROM <quotedTable>" (query is passed through
// the readonly guard as defense-in-depth even though it's built in-process)
// and returns every row as a column-name -> value map.
func FetchAllRows(ctx context.Context, db Queryer, quotedTable string) ([]map[string]interface{}, error) {
	return FetchAllRowsSelect(ctx, db, "*", quotedTable)
}

// FetchAllRowsSelect is FetchAllRows with the engine's own select list.
func FetchAllRowsSelect(ctx context.Context, db Queryer, selectList, quotedTable string) ([]map[string]interface{}, error) {
	query := fmt.Sprintf("SELECT %s FROM %s", selectList, quotedTable)
	if err := readonly.Check(query); err != nil {
		return nil, err
	}

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying %s: %w", quotedTable, err)
	}
	defer rows.Close()

	return ScanRows(rows)
}

// CountRows counts the rows of a table.
func CountRows(ctx context.Context, db Queryer, quotedTable string) (int64, error) {
	rows, err := db.QueryContext(ctx, "SELECT COUNT(*) FROM "+quotedTable)
	if err != nil {
		return 0, fmt.Errorf("counting the rows of %s: %w", quotedTable, err)
	}
	defer rows.Close()
	var n int64
	for rows.Next() {
		if err := rows.Scan(&n); err != nil {
			return 0, err
		}
	}
	return n, rows.Err()
}

// EachRow reads a whole table with one query and hands its rows to handle in portions.
func EachRow(ctx context.Context, db Queryer, selectList, quotedTable string, portion int, handle func([]map[string]interface{}) error) error {
	query := fmt.Sprintf("SELECT %s FROM %s", selectList, quotedTable)
	if err := readonly.Check(query); err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("querying %s: %w", quotedTable, err)
	}
	defer rows.Close()
	for {
		part, err := scanUpTo(rows, portion)
		if err != nil {
			return err
		}
		if len(part) > 0 {
			if err := handle(part); err != nil {
				return err
			}
		}
		if len(part) < portion {
			return nil
		}
	}
}

// ColumnTypes runs a two-column query (name, type) and returns it as a map.
func ColumnTypes(ctx context.Context, db Queryer, query string, args ...any) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("reading column types: %w", err)
	}
	defer rows.Close()
	types := map[string]string{}
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			return nil, fmt.Errorf("reading column types: %w", err)
		}
		types[name] = typ
	}
	return types, rows.Err()
}

// CountOrphans counts rows in a child table whose foreign-key column has a
// non-NULL value that doesn't exist in the parent table's referenced column
// — i.e. broken referential integrity. Table/column identifiers must already
// be dialect-quoted by the caller (each engine has its own quoting rules);
// the query shape itself (NOT EXISTS over a correlated subquery) is standard
// SQL supported identically by all 5 engines, so this one implementation
// covers Postgres, MySQL/MariaDB, MSSQL, Oracle, and SQLite.
func CountOrphans(ctx context.Context, db *sql.DB, quotedChildTable, quotedChildCol, quotedParentTable, quotedParentCol string) (int64, error) {
	query := fmt.Sprintf(
		`SELECT COUNT(*) FROM %s c WHERE c.%s IS NOT NULL AND NOT EXISTS (SELECT 1 FROM %s p WHERE p.%s = c.%s)`,
		quotedChildTable, quotedChildCol, quotedParentTable, quotedParentCol, quotedChildCol,
	)
	if err := readonly.Check(query); err != nil {
		return 0, err
	}

	var count int64
	if err := db.QueryRowContext(ctx, query).Scan(&count); err != nil {
		return 0, fmt.Errorf("counting orphans in %s.%s: %w", quotedChildTable, quotedChildCol, err)
	}
	return count, nil
}

// RowHash computes a deterministic SHA-256 hash of a row: columns are sorted
// alphabetically and values normalized (see Normalize) so the hash doesn't
// depend on column order or engine-specific value representation.
func RowHash(row map[string]interface{}) string {
	cols := make([]string, 0, len(row))
	for c := range row {
		cols = append(cols, c)
	}
	sort.Strings(cols)

	var b strings.Builder
	for _, c := range cols {
		b.WriteString(c)
		b.WriteByte('=')
		b.WriteString(Normalize(row[c]))
		b.WriteByte('\x1f')
	}

	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// TableHash combines every row's hash into one table-level checksum, order-
// independent so it doesn't depend on the source engine's default scan order.
func TableHash(rows []map[string]interface{}) string {
	hashes := make([]string, len(rows))
	for i, row := range rows {
		hashes[i] = RowHash(row)
	}
	return TableHashFromRowHashes(hashes)
}

// TableHashFromRowHashes combines precomputed row hashes into the same
// table-level checksum TableHash produces, without requiring every row to
// be held in memory at once as []map[string]interface{} — the streaming
// scan accumulates just the (small, fixed-size) hash strings per page
// instead. Does not mutate the input slice.
func TableHashFromRowHashes(hashes []string) string {
	sorted := make([]string, len(hashes))
	copy(sorted, hashes)
	sort.Strings(sorted)

	sum := sha256.Sum256([]byte(strings.Join(sorted, "\x1e")))
	return hex.EncodeToString(sum[:])
}
