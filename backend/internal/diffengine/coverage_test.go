// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"reflect"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
)

func covTbl(name string, pk bool) adapters.TableMetadata {
	return adapters.TableMetadata{TableName: name, Columns: []adapters.ColumnMetadata{{TableName: name, ColumnName: "id", IsPrimaryKey: pk}}}
}

func TestComputeCoverage(t *testing.T) {
	meta := []adapters.TableMetadata{covTbl("loans", true), covTbl("audit_trail", false), covTbl("scratch", false), covTbl("clients", true)}
	fks := []adapters.ForeignKey{
		{FromTable: "loans", FromColumn: "client_id", ToTable: "clients", ToColumn: "id"},
		{FromTable: "loans", FromColumn: "client_id", ToTable: "clients", ToColumn: "id"}, // duplicate row from the engine
		{FromTable: "scratch", FromColumn: "loan_id", ToTable: "loans", ToColumn: "id"},
	}
	got := ComputeCoverage(meta, fks, map[string]bool{"loans": true, "audit_trail": true})

	want := []CoverageFinding{
		{Kind: CoverageNoPrimaryKey, Table: "audit_trail"},
		{Kind: CoverageUnmonitoredParent, Table: "loans", Detail: "client_id -> clients.id", Other: "clients"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestComputeCoverageIgnoresUnmonitoredAndSelfReferences(t *testing.T) {
	meta := []adapters.TableMetadata{covTbl("tree", true), covTbl("junk", false)}
	fks := []adapters.ForeignKey{{FromTable: "tree", FromColumn: "parent_id", ToTable: "tree", ToColumn: "id"}}
	if got := ComputeCoverage(meta, fks, map[string]bool{"tree": true}); len(got) != 0 {
		t.Fatalf("expected clean, got %+v", got) // junk lacks a PK but is not monitored; self-FK is fine
	}
}

func TestComputeCoverageEmptyIsNonNilSlice(t *testing.T) {
	if got := ComputeCoverage(nil, nil, nil); got == nil {
		t.Fatal("must be an empty slice so JSON encodes [] not null")
	}
}
