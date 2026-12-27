// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"sort"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
)

// PrimaryKeyColumns extracts the primary-key column names (as reported by
// GetMetadata) from a table's columns, sorted for deterministic ordering.
func PrimaryKeyColumns(columns []adapters.ColumnMetadata) []string {
	var pk []string
	for _, c := range columns {
		if c.IsPrimaryKey {
			pk = append(pk, c.ColumnName)
		}
	}
	sort.Strings(pk)
	return pk
}

// RowKey computes a stable identity for a row so the differ can match it
// across two snapshots. With a declared primary key (single or composite),
// the key is derived from those column values, so an UPDATE is detected as
// the same row with a different hash. Without one, the key falls back to the
// row's own content hash: two snapshots can then only agree a row is
// "the same" if every column is identical, so any change to a keyless row
// surfaces as a DELETE of the old values plus an INSERT of the new ones
// rather than an UPDATE — there is no way to prove identity otherwise.
func RowKey(pkColumns []string, row map[string]interface{}) string {
	if len(pkColumns) == 0 {
		return "nopk:" + RowHash(row)
	}

	var b strings.Builder
	b.WriteString("pk:")
	for _, col := range pkColumns {
		b.WriteString(Normalize(row[col]))
		b.WriteByte('\x1f')
	}
	return b.String()
}

// HasNaturalKey reports whether rows from this table can be matched across
// snapshots by identity (declared PK) rather than only by full-row equality.
func HasNaturalKey(pkColumns []string) bool {
	return len(pkColumns) > 0
}
