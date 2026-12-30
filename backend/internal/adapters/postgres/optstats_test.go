// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"testing"
	"time"
)

type row = map[string]interface{}

func statsRow(name string, more row) row {
	r := row{"id": name, "schema_name": "s", "table_name": name, "kind": "r", "reltuples": -1.0, "has_stats": false, "threshold": "50", "factor": "0.1", "changes": int64(0), "live": int64(0)}
	for k, v := range more {
		r[k] = v
	}
	return r
}

func TestMissingOnlyWhenAutovacuumShouldHaveCome(t *testing.T) {
	ten, many := row{"changes": int64(10), "live": int64(10)}, row{"changes": int64(5000), "live": int64(5000)}
	off := row{"changes": int64(10), "live": int64(10), "own_enabled": "false"}
	for _, c := range []struct {
		name      string
		row       row
		automatic bool
		want      bool
	}{
		{"small", ten, true, false}, {"small, without autovacuum", ten, false, true}, {"small, autovacuum off for the table", off, true, true},
		{"many rows", many, true, true}, {"empty", nil, false, false},
	} {
		if o := statsObjects([]row{statsRow("t", c.row)}, c.automatic, time.Now())[0]; o.Missing != c.want {
			t.Errorf("%s: %+v", c.name, o)
		}
	}
}

func TestAPartitionedTableIsJudgedByItsPartitions(t *testing.T) {
	day := int64(24 * 3600)
	parent := func(more row) row {
		r := statsRow("p", more)
		r["kind"], r["changes"], r["live"] = "p", nil, nil
		return r
	}
	leaf := func(more row) row {
		r := statsRow("leaf", more)
		r["parent_id"], r["parent_schema"], r["parent_name"] = "sub", "s", "p"
		return r
	}
	sub := statsRow("sub", row{"kind": "p", "parent_id": "p", "parent_schema": "s", "parent_name": "p", "has_stats": true, "age": 40 * day})
	for _, c := range []struct {
		name               string
		parent, leaf       row
		missing, unchanged bool
	}{
		{"never analysed", nil, row{"live": int64(900)}, true, true},
		{"never analysed, ten rows", nil, row{"live": int64(10)}, false, true},
		{"old, nothing changed", row{"has_stats": true, "age": 40 * day}, row{"has_stats": true, "age": 40*day - 60}, false, true},
		{"old, rows changed", row{"has_stats": true, "age": 40 * day}, row{"has_stats": true, "age": 40 * day, "changes": int64(3)}, false, false},
		{"old, partition analysed since", row{"has_stats": true, "age": 40 * day}, row{"has_stats": true, "age": 2 * day}, false, false},
	} {
		if o := statsObjects([]row{parent(c.parent), sub, leaf(c.leaf)}, true, time.Now())[0]; o.Missing != c.missing || o.Unchanged != c.unchanged {
			t.Errorf("%s: %+v", c.name, o)
		}
	}
}
