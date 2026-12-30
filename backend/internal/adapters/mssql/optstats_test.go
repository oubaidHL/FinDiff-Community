// SPDX-License-Identifier: AGPL-3.0-only

package mssql

import (
	"testing"
	"time"
)

func TestStatisticsThatNobodyHasToRenew(t *testing.T) {
	type row = map[string]interface{}
	base := func(name string, more row) row {
		r := row{"schema_name": "dbo", "table_name": "t", "table_rows": int64(5000), "stats_name": name, "readable": int64(1), "age": int64(60), "modification_counter": int64(4000)}
		for k, v := range more {
			r[k] = v
		}
		return r
	}
	got, _ := statsObjects([]row{
		base("columnstore", row{"index_type": int64(5), "of_index": int64(1), "age": nil, "modification_counter": nil}),
		base("nonclustered columnstore", row{"index_type": int64(6), "of_index": int64(1), "age": nil, "modification_counter": nil}),
		base("by hand", nil),
		base("made by a query", row{"auto_created": true}),
		base("made by a query, never renewed", row{"auto_created": true, "no_recompute": true}),
		base("hidden", row{"modification_counter": nil}),
	}, true, 160, time.Now())
	stale := map[string]bool{"by hand": true, "made by a query": false, "made by a query, never renewed": true, "hidden": false}
	if len(got) != 1+len(stale) {
		t.Fatalf("%+v", got)
	}
	for _, o := range got[1:] {
		if want, ok := stale[o.Name]; !ok || o.Stale != want || o.Missing {
			t.Errorf("%+v", o)
		}
		if o.Name == "hidden" && !o.Unchanged {
			t.Errorf("a change that nobody can see is not known: %+v", o)
		}
	}
}
