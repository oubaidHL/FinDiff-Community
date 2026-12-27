// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"reflect"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
)

func TestClusterByForeignKeysGroupsConnectedTables(t *testing.T) {
	fks := []adapters.ForeignKey{
		{FromTable: "public.tbl_loan_payments", FromColumn: "loan_id", ToTable: "public.tbl_loans", ToColumn: "id"},
		{FromTable: "public.tbl_loan_status", FromColumn: "loan_id", ToTable: "public.tbl_loans", ToColumn: "id"},
		{FromTable: "public.tbl_risk_tiers", FromColumn: "score_band_id", ToTable: "public.tbl_score_bands", ToColumn: "id"},
	}

	clusters := clusterByForeignKeys(fks)

	if len(clusters) != 2 {
		t.Fatalf("expected 2 clusters, got %d: %+v", len(clusters), clusters)
	}

	loanCluster := []string{"public.tbl_loan_payments", "public.tbl_loan_status", "public.tbl_loans"}
	riskCluster := []string{"public.tbl_risk_tiers", "public.tbl_score_bands"}

	var gotLoan, gotRisk bool
	for _, c := range clusters {
		if reflect.DeepEqual(c, loanCluster) {
			gotLoan = true
		}
		if reflect.DeepEqual(c, riskCluster) {
			gotRisk = true
		}
	}
	if !gotLoan {
		t.Errorf("expected loan cluster %v among %+v", loanCluster, clusters)
	}
	if !gotRisk {
		t.Errorf("expected risk cluster %v among %+v", riskCluster, clusters)
	}
}

func TestClusterByForeignKeysTransitiveChain(t *testing.T) {
	// A -> B -> C should all end up in one cluster even though A and C never
	// directly reference each other.
	fks := []adapters.ForeignKey{
		{FromTable: "A", FromColumn: "b_id", ToTable: "B", ToColumn: "id"},
		{FromTable: "B", FromColumn: "c_id", ToTable: "C", ToColumn: "id"},
	}
	clusters := clusterByForeignKeys(fks)
	if len(clusters) != 1 || len(clusters[0]) != 3 {
		t.Fatalf("expected one 3-table cluster, got %+v", clusters)
	}
}

func TestClusterByForeignKeysNoEdgesProducesNoClusters(t *testing.T) {
	if clusters := clusterByForeignKeys(nil); len(clusters) != 0 {
		t.Fatalf("expected no clusters for no foreign keys, got %+v", clusters)
	}
}

func TestClusterByForeignKeysDeterministicOrder(t *testing.T) {
	fks := []adapters.ForeignKey{
		{FromTable: "Z", FromColumn: "x", ToTable: "A", ToColumn: "id"},
	}
	c1 := clusterByForeignKeys(fks)
	c2 := clusterByForeignKeys(fks)
	if !reflect.DeepEqual(c1, c2) {
		t.Fatalf("expected deterministic output, got %+v vs %+v", c1, c2)
	}
	if !reflect.DeepEqual(c1[0], []string{"A", "Z"}) {
		t.Fatalf("expected members sorted within cluster, got %+v", c1[0])
	}
}
