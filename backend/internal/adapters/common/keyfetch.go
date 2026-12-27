// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/readonly"
)

// KeyTuple is one primary key (all its columns, in primary-key order) named by a change feed.
type KeyTuple struct {
	Vals  []any
	Canon string // the normalised values joined: equal keys have equal Canon
}

func NewKeyTuple(vals []any) KeyTuple {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = Normalize(v)
	}
	return KeyTuple{Vals: vals, Canon: strings.Join(parts, "\x1f")}
}

const keyFetchChunk = 300

// ResolveChangedKeys turns the keys a change feed named into ChangedRows. The feed only says
// WHICH rows changed; their content is read from the table itself, so the feed's own value
// formatting can never cause a false difference. A key whose row is gone is a delete. Keys
// are processed in a stable order and read in chunks.
func ResolveChangedKeys(ctx context.Context, db *sql.DB, quote func(string) string, placeholder func(int) string, table string, pkColumns []string, keys map[string]KeyTuple) ([]adapters.ChangedRow, error) {
	ordered := make([]KeyTuple, 0, len(keys))
	for _, k := range keys {
		ordered = append(ordered, k)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Canon < ordered[j].Canon })

	found := map[string]map[string]interface{}{}
	for start := 0; start < len(ordered); start += keyFetchChunk {
		end := start + keyFetchChunk
		if end > len(ordered) {
			end = len(ordered)
		}
		rows, err := fetchByKeys(ctx, db, quote, placeholder, table, pkColumns, ordered[start:end])
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			vals := make([]any, len(pkColumns))
			for i, c := range pkColumns {
				vals[i] = rowValue(r, c)
			}
			found[NewKeyTuple(vals).Canon] = r
		}
	}

	out := make([]adapters.ChangedRow, 0, len(ordered))
	for _, k := range ordered {
		pk := make(map[string]interface{}, len(pkColumns))
		if row, ok := found[k.Canon]; ok {
			for _, c := range pkColumns {
				pk[c] = rowValue(row, c)
			}
			out = append(out, adapters.ChangedRow{PrimaryKey: pk, Data: row})
			continue
		}
		for i, c := range pkColumns {
			pk[c] = k.Vals[i]
		}
		out = append(out, adapters.ChangedRow{PrimaryKey: pk, Deleted: true})
	}
	return out, nil
}

func rowValue(row map[string]interface{}, col string) interface{} {
	if v, ok := row[col]; ok {
		return v
	}
	for k, v := range row {
		if strings.EqualFold(k, col) {
			return v
		}
	}
	return nil
}

func fetchByKeys(ctx context.Context, db *sql.DB, quote func(string) string, placeholder func(int) string, table string, pkColumns []string, keys []KeyTuple) ([]map[string]interface{}, error) {
	var where strings.Builder
	var args []any
	n := 0
	if len(pkColumns) == 1 {
		where.WriteString(quote(pkColumns[0]) + " IN (")
		for i, k := range keys {
			if i > 0 {
				where.WriteString(", ")
			}
			n++
			where.WriteString(placeholder(n))
			args = append(args, k.Vals[0])
		}
		where.WriteString(")")
	} else {
		for i, k := range keys {
			if i > 0 {
				where.WriteString(" OR ")
			}
			where.WriteString("(")
			for j, c := range pkColumns {
				if j > 0 {
					where.WriteString(" AND ")
				}
				n++
				where.WriteString(quote(c) + " = " + placeholder(n))
				args = append(args, k.Vals[j])
			}
			where.WriteString(")")
		}
	}
	q := "SELECT * FROM " + quote(table) + " WHERE " + where.String()
	if err := readonly.Check(q); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("reading changed rows of %s: %w", table, err)
	}
	defer rows.Close()
	return ScanRows(rows)
}
