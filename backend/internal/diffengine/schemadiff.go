// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
)

// Schema change kinds, stored in schema_changes.kind and used as the alert
// "change type" so alert rules can filter on them.
const (
	SchemaTableAdded        = "TABLE_ADDED"
	SchemaTableDropped      = "TABLE_DROPPED"
	SchemaColumnAdded       = "COLUMN_ADDED"
	SchemaColumnDropped     = "COLUMN_DROPPED"
	SchemaColumnTypeChanged = "COLUMN_TYPE_CHANGED"
	SchemaPrimaryKeyChanged = "PRIMARY_KEY_CHANGED"
)

// SchemaColumn / SchemaTable are the persisted shape of a database's
// structure. They are deliberately minimal (name, type, PK membership) because
// that is all the adapters report uniformly across engines; nullability,
// defaults and indexes are not available and so are not tracked.
type SchemaColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
	PK   bool   `json:"pk,omitempty"`
}

type SchemaTable struct {
	Name    string         `json:"name"` // qualified: schema.table or table
	Columns []SchemaColumn `json:"columns"`
}

type SchemaChange struct {
	Table  string
	Kind   string
	Column string
	Old    string
	New    string
}

// ToSchema converts adapter metadata into the persisted shape, sorted so the
// stored JSON is deterministic (a baseline must not "change" just because the
// engine returned tables in a different order).
func ToSchema(meta []adapters.TableMetadata) []SchemaTable {
	out := make([]SchemaTable, 0, len(meta))
	for _, t := range meta {
		st := SchemaTable{Name: t.QualifiedName(), Columns: make([]SchemaColumn, 0, len(t.Columns))}
		for _, c := range t.Columns {
			st.Columns = append(st.Columns, SchemaColumn{Name: c.ColumnName, Type: normalizeType(c.DataType), PK: c.IsPrimaryKey})
		}
		sort.Slice(st.Columns, func(i, j int) bool { return st.Columns[i].Name < st.Columns[j].Name })
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// normalizeType trims and lower-cases so cosmetic differences between scans
// (whitespace, case) are not reported as type changes.
func normalizeType(t string) string { return strings.ToLower(strings.TrimSpace(t)) }

func pkSet(cols []SchemaColumn) string {
	var names []string
	for _, c := range cols {
		if c.PK {
			names = append(names, c.Name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// DiffSchemas reports what changed between two schema shapes, in a stable
// order. A renamed table or column is reported as a drop plus an add: the
// adapters give no way to tell a rename from the two.
func DiffSchemas(old, cur []SchemaTable) []SchemaChange {
	oldBy := map[string]SchemaTable{}
	for _, t := range old {
		oldBy[t.Name] = t
	}
	curBy := map[string]SchemaTable{}
	for _, t := range cur {
		curBy[t.Name] = t
	}

	var changes []SchemaChange

	names := make([]string, 0, len(curBy)+len(oldBy))
	seen := map[string]bool{}
	for n := range oldBy {
		names = append(names, n)
		seen[n] = true
	}
	for n := range curBy {
		if !seen[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)

	for _, name := range names {
		o, hadOld := oldBy[name]
		c, hasCur := curBy[name]
		switch {
		case !hadOld:
			changes = append(changes, SchemaChange{Table: name, Kind: SchemaTableAdded, New: fmt.Sprintf("%d columns", len(c.Columns))})
		case !hasCur:
			changes = append(changes, SchemaChange{Table: name, Kind: SchemaTableDropped, Old: fmt.Sprintf("%d columns", len(o.Columns))})
		default:
			changes = append(changes, diffColumns(name, o, c)...)
		}
	}
	return changes
}

func diffColumns(table string, o, c SchemaTable) []SchemaChange {
	oldCols := map[string]SchemaColumn{}
	for _, col := range o.Columns {
		oldCols[col.Name] = col
	}
	curCols := map[string]SchemaColumn{}
	for _, col := range c.Columns {
		curCols[col.Name] = col
	}

	var out []SchemaChange
	for _, col := range o.Columns { // already sorted by ToSchema
		nc, ok := curCols[col.Name]
		switch {
		case !ok:
			out = append(out, SchemaChange{Table: table, Kind: SchemaColumnDropped, Column: col.Name, Old: col.Type})
		case nc.Type != col.Type:
			out = append(out, SchemaChange{Table: table, Kind: SchemaColumnTypeChanged, Column: col.Name, Old: col.Type, New: nc.Type})
		}
	}
	for _, col := range c.Columns {
		if _, ok := oldCols[col.Name]; !ok {
			out = append(out, SchemaChange{Table: table, Kind: SchemaColumnAdded, Column: col.Name, New: col.Type})
		}
	}
	if op, np := pkSet(o.Columns), pkSet(c.Columns); op != np {
		out = append(out, SchemaChange{Table: table, Kind: SchemaPrimaryKeyChanged, Old: orNone(op), New: orNone(np)})
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}
