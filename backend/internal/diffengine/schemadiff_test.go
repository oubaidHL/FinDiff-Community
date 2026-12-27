// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"reflect"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
)

func tbl(name string, cols ...SchemaColumn) SchemaTable {
	return SchemaTable{Name: name, Columns: cols}
}
func col(name, typ string, pk bool) SchemaColumn { return SchemaColumn{Name: name, Type: typ, PK: pk} }

func kinds(cs []SchemaChange) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Kind + ":" + c.Table + ":" + c.Column
	}
	return out
}

func TestDiffSchemasNoChange(t *testing.T) {
	s := []SchemaTable{tbl("T", col("id", "int", true), col("v", "text", false))}
	if got := DiffSchemas(s, s); len(got) != 0 {
		t.Fatalf("identical schemas produced changes: %+v", got)
	}
}

func TestDiffSchemasAllKinds(t *testing.T) {
	old := []SchemaTable{
		tbl("KEEP", col("id", "int", true), col("gone", "text", false), col("amount", "int", false)),
		tbl("DROPME", col("id", "int", true)),
	}
	cur := []SchemaTable{
		tbl("KEEP", col("id", "int", true), col("amount", "bigint", false), col("fresh", "text", false)),
		tbl("NEWTBL", col("id", "int", true), col("x", "text", false)),
	}
	got := kinds(DiffSchemas(old, cur))
	want := []string{
		"TABLE_DROPPED:DROPME:",
		"COLUMN_DROPPED:KEEP:gone",
		"COLUMN_TYPE_CHANGED:KEEP:amount",
		"COLUMN_ADDED:KEEP:fresh",
		"TABLE_ADDED:NEWTBL:",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func TestDiffSchemasTypeChangeCarriesOldAndNew(t *testing.T) {
	got := DiffSchemas([]SchemaTable{tbl("T", col("a", "int", false))}, []SchemaTable{tbl("T", col("a", "bigint", false))})
	if len(got) != 1 || got[0].Old != "int" || got[0].New != "bigint" {
		t.Fatalf("unexpected: %+v", got)
	}
}

func TestDiffSchemasPrimaryKeyChange(t *testing.T) {
	old := []SchemaTable{tbl("T", col("id", "int", true), col("code", "text", false))}
	cur := []SchemaTable{tbl("T", col("id", "int", true), col("code", "text", true))}
	got := DiffSchemas(old, cur)
	if len(got) != 1 || got[0].Kind != SchemaPrimaryKeyChanged || got[0].Old != "id" || got[0].New != "code,id" {
		t.Fatalf("unexpected: %+v", got)
	}
	// losing the PK entirely is reported readably, not as an empty string
	got = DiffSchemas(old, []SchemaTable{tbl("T", col("id", "int", false), col("code", "text", false))})
	if len(got) != 1 || got[0].New != "(none)" {
		t.Fatalf("unexpected: %+v", got)
	}
}

func TestDiffSchemasRenameIsDropPlusAdd(t *testing.T) {
	got := kinds(DiffSchemas(
		[]SchemaTable{tbl("T", col("old_name", "text", false))},
		[]SchemaTable{tbl("T", col("new_name", "text", false))}))
	want := []string{"COLUMN_DROPPED:T:old_name", "COLUMN_ADDED:T:new_name"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestToSchemaIsOrderAndCaseInsensitiveForBaselines(t *testing.T) {
	a := []adapters.TableMetadata{
		{TableName: "B", Columns: []adapters.ColumnMetadata{{ColumnName: "z", DataType: "INTEGER"}, {ColumnName: "a", DataType: " Text "}}},
		{TableName: "A", Columns: []adapters.ColumnMetadata{{ColumnName: "id", DataType: "int", IsPrimaryKey: true}}},
	}
	b := []adapters.TableMetadata{ // same shape, different order and type casing
		{TableName: "A", Columns: []adapters.ColumnMetadata{{ColumnName: "id", DataType: "INT", IsPrimaryKey: true}}},
		{TableName: "B", Columns: []adapters.ColumnMetadata{{ColumnName: "a", DataType: "text"}, {ColumnName: "z", DataType: "integer"}}},
	}
	if d := DiffSchemas(ToSchema(a), ToSchema(b)); len(d) != 0 {
		t.Fatalf("cosmetic differences reported as changes: %+v", d)
	}
}

func TestToSchemaQualifiesNamesWithSchema(t *testing.T) {
	s := ToSchema([]adapters.TableMetadata{{SchemaName: "public", TableName: "loans"}})
	if s[0].Name != "public.loans" {
		t.Fatalf("name = %q", s[0].Name)
	}
}
