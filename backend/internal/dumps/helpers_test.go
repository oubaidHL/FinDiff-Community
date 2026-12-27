// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import "github.com/networkini/findiff/backend/internal/adapters"

type fk struct{ child, parent string }

func toFKs(in []fk) []adapters.ForeignKey {
	out := make([]adapters.ForeignKey, len(in))
	for i, f := range in {
		out[i] = adapters.ForeignKey{FromTable: f.child, FromColumn: "id", ToTable: f.parent, ToColumn: "id"}
	}
	return out
}

func mustMeta(table string, cols ...string) []adapters.TableMetadata {
	t := adapters.TableMetadata{TableName: table}
	for i, c := range cols {
		t.Columns = append(t.Columns, adapters.ColumnMetadata{TableName: table, ColumnName: c, IsPrimaryKey: i == 0})
	}
	return []adapters.TableMetadata{t}
}
