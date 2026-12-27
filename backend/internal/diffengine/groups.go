// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"fmt"
	"sort"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
)

// SuggestGroups inspects the live schema's foreign keys and returns clusters
// of tables connected to each other — a first cut at "which tables make up
// one module" (e.g. loan origination = TBL_LOANS + TBL_LOAN_PAYMENTS +
// TBL_LOAN_STATUS, linked by FKs) for the user to turn into a Table Group
// with one click. Only clusters with more than one table are returned —
// an isolated table isn't a suggestion.
func (svc *Service) SuggestGroups(ctx context.Context, databaseID string) ([][]string, error) {
	dbCfg, err := svc.store.GetMonitoredDatabase(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	if dbCfg == nil {
		return nil, fmt.Errorf("monitored database %s not found", databaseID)
	}

	connStr, err := svc.box.DecryptConnection(dbCfg.ConnectionStringEncrypted)
	if err != nil {
		return nil, fmt.Errorf("decrypting connection string: %w", err)
	}
	adapter, err := registry.Open(ctx, dbCfg.EngineType, connStr)
	if err != nil {
		return nil, err
	}
	defer adapter.Close()

	fks, err := adapter.GetForeignKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading foreign keys: %w", err)
	}

	return clusterByForeignKeys(fks), nil
}

// clusterByForeignKeys finds connected components of the undirected graph
// where an edge exists between two tables whenever one references the
// other, using union-find. Deterministic ordering (sorted clusters, sorted
// members) so repeated calls against an unchanged schema return the same
// result.
func clusterByForeignKeys(fks []adapters.ForeignKey) [][]string {
	parent := map[string]string{}

	var find func(string) string
	find = func(x string) string {
		if _, ok := parent[x]; !ok {
			parent[x] = x
		}
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	union := func(a, b string) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[ra] = rb
		}
	}

	for _, fk := range fks {
		union(fk.FromTable, fk.ToTable)
	}

	groups := map[string][]string{}
	for table := range parent {
		root := find(table)
		groups[root] = append(groups[root], table)
	}

	var clusters [][]string
	for _, members := range groups {
		if len(members) > 1 {
			sort.Strings(members)
			clusters = append(clusters, members)
		}
	}
	sort.Slice(clusters, func(i, j int) bool { return clusters[i][0] < clusters[j][0] })

	return clusters
}
