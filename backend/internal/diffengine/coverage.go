// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"fmt"
	"sort"

	"github.com/networkini/findiff/backend/internal/adapters"
)

// Coverage finding kinds.
const (
	// CoverageNoPrimaryKey: a monitored table without a primary key. Row-level
	// diffing identifies rows by key, so without one every edit looks like a
	// delete plus an insert (or rows collide), and the timeline is unreliable.
	CoverageNoPrimaryKey = "no_primary_key"
	// CoverageUnmonitoredParent: a monitored table has a foreign key to a table
	// that is not monitored, so changes to the rows it depends on go unseen.
	CoverageUnmonitoredParent = "unmonitored_parent"
)

// CoverageFinding is one gap between what is monitored and what the monitored
// data depends on or needs in order to be diffed correctly.
type CoverageFinding struct {
	Kind   string
	Table  string // the monitored table the finding is about
	Detail string // for unmonitored_parent: "<column> -> <parent table>.<parent column>"
	Other  string // for unmonitored_parent: the unmonitored parent table
}

// ComputeCoverage is pure: it only needs the live schema and the set of
// monitored table names (qualified, as TableMetadata.QualifiedName), so it
// behaves identically on every engine. Unmonitored tables are never reported
// for lacking a key — only tables the user chose to watch matter.
func ComputeCoverage(meta []adapters.TableMetadata, fks []adapters.ForeignKey, monitored map[string]bool) []CoverageFinding {
	out := make([]CoverageFinding, 0)

	for _, t := range meta {
		name := t.QualifiedName()
		if !monitored[name] {
			continue
		}
		hasPK := false
		for _, c := range t.Columns {
			if c.IsPrimaryKey {
				hasPK = true
				break
			}
		}
		if !hasPK {
			out = append(out, CoverageFinding{Kind: CoverageNoPrimaryKey, Table: name})
		}
	}

	seen := map[string]bool{}
	for _, fk := range fks {
		if !monitored[fk.FromTable] || monitored[fk.ToTable] || fk.FromTable == fk.ToTable {
			continue
		}
		key := fk.FromTable + "|" + fk.FromColumn + "|" + fk.ToTable + "|" + fk.ToColumn
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, CoverageFinding{
			Kind:   CoverageUnmonitoredParent,
			Table:  fk.FromTable,
			Detail: fmt.Sprintf("%s -> %s.%s", fk.FromColumn, fk.ToTable, fk.ToColumn),
			Other:  fk.ToTable,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Table != out[j].Table {
			return out[i].Table < out[j].Table
		}
		return out[i].Detail < out[j].Detail
	})
	return out
}

// CheckCoverage runs ComputeCoverage against the live database and the saved
// monitoring configuration.
func (svc *Service) CheckCoverage(ctx context.Context, databaseID string) ([]CoverageFinding, error) {
	adapter, _, err := svc.openAdapterFor(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	defer adapter.Close()

	meta, err := adapter.GetMetadata(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading schema: %w", err)
	}
	fks, err := adapter.GetForeignKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading foreign keys: %w", err)
	}
	mappings, err := svc.store.ListMonitoredTableMappings(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	monitored := make(map[string]bool, len(mappings))
	for _, m := range mappings {
		monitored[m.RawTableName] = true
	}
	return ComputeCoverage(meta, fks, monitored), nil
}
