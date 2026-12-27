// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"context"
	"fmt"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/tabledef"
)

// planCreations decides the target name of every table the import will create
// and checks that creating them is possible: same engine, a writer that can run
// DDL, and no clash with a table that already exists.
func planCreations(ctx context.Context, w adapters.RowWriter, plan []*planTable, meta []adapters.TableMetadata, dumpEngine, targetEngine string) (adapters.DDLWriter, []problem) {
	any := false
	for _, p := range plan {
		if p.create {
			any = true
			break
		}
	}
	if !any {
		return nil, nil
	}
	if dumpEngine != targetEngine {
		return nil, []problem{{"error", fmt.Sprintf("creating tables needs a dump from the same engine (the dump is from %s, the target is %s); cross-engine type mapping is not supported", dumpEngine, targetEngine)}}
	}
	dw, ok := w.(adapters.DDLWriter)
	if !ok {
		return nil, []problem{{"error", fmt.Sprintf("creating tables is not supported on %s", targetEngine)}}
	}
	existing := map[string]bool{}
	for _, t := range meta {
		existing[strings.ToLower(t.QualifiedName())] = true
	}
	var out, omitted []problem
	for _, p := range plan {
		if !p.create {
			continue
		}
		table, left, err := tabledef.Parse(dumpEngine, p.def.Create, p.def.After)
		if err == nil {
			for _, c := range p.cols {
				if !table.HasColumn(c.Name) {
					err = fmt.Errorf("its definition has no column %s", c.Name)
				}
			}
		}
		if err != nil {
			out = append(out, problem{"error", fmt.Sprintf("%s: cannot be created: %v", p.name, err)})
			p.skip, p.skipWhy = true, "cannot be created"
			continue
		}
		p.table = table
		for _, l := range left {
			omitted = append(omitted, problem{"warn", fmt.Sprintf("%s: created without %s", p.name, l)})
		}
		name, err := dw.NewTableName(ctx, p.name)
		if err != nil {
			out = append(out, problem{"error", fmt.Sprintf("%s: %v", p.name, err)})
			p.skip, p.skipWhy = true, "cannot be created"
			continue
		}
		if existing[strings.ToLower(name)] {
			out = append(out, problem{"error", fmt.Sprintf("%s: would be created as %s, which already exists in the target", p.name, name)})
			p.skip, p.skipWhy = true, "name already taken"
			continue
		}
		p.target = name
		for _, c := range p.cols {
			p.tcols = append(p.tcols, c.Name)
			if c.PK {
				p.pk = append(p.pk, c.Name)
			}
		}
		if !dw.TransactionalDDL() {
			out = append(out, problem{"warn", fmt.Sprintf("%s: %s commits table creation immediately; if the load fails the new tables are dropped again", name, targetEngine)})
		}
	}
	// One notice per import is enough.
	return dw, append(dedupeWarnings(out), omitted...)
}

func dedupeWarnings(in []problem) []problem {
	seen := map[string]bool{}
	var out []problem
	for _, p := range in {
		key := p.level + ":" + p.msg
		if p.level == "warn" {
			if i := strings.Index(p.msg, ": "); i >= 0 {
				key = p.level + ":" + p.msg[i+2:]
			}
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	return out
}
