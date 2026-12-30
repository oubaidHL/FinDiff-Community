// SPDX-License-Identifier: AGPL-3.0-only

package oracle

import (
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
)

type row = map[string]interface{}

func TestObjectsFromTheViews(t *testing.T) {
	base := func(more row) row {
		r := row{"OWNER": "A", "TABLE_NAME": "T", "SEGMENT_CREATED": "YES", "LAST_ANALYZED": "2026-12-01 03:00:00", "NUM_ROWS": int64(10), "STALE_STATS": "NO"}
		for k, v := range more {
			r[k] = v
		}
		return r
	}
	got := oracleObjects(
		[]row{
			base(nil),
			base(row{"LAST_ANALYZED": "2026-12-02 09:00:00", "STALE_STATS": nil}), // real-time statistics of the same table
			base(row{"TABLE_NAME": "NEVER", "LAST_ANALYZED": nil, "NUM_ROWS": nil, "STALE_STATS": nil}),
			base(row{"TABLE_NAME": "EMPTY", "LAST_ANALYZED": nil, "NUM_ROWS": nil, "SEGMENT_CREATED": "NO"}),
			base(row{"TABLE_NAME": "LOCKED", "STATTYPE_LOCKED": "ALL"}),
		},
		[]row{base(row{"PARTITION_NAME": "P1", "STALE_STATS": "YES"}), base(row{"PARTITION_NAME": "P1", "SUBPARTITION_NAME": "S1"})},
		[]row{base(row{"INDEX_NAME": "I"})},
		[]row{{"OWNER": "A", "TABLE_NAME": "T", "PARTITION_NAME": "P1", "CHANGES": "7"}},
		true, []row{{"OWNER": "A", "TABLE_NAME": "T"}})

	if len(got) != 7 {
		t.Fatalf("%d objects: %+v", len(got), got)
	}
	if o := got[0]; o.LastAnalyzed.Format(statsTimeFormat) != "2026-12-01 03:00:00" || !o.Incremental || !o.Unchanged || o.Missing || o.Stale {
		t.Errorf("table: %+v", o)
	}
	if o := got[1]; !o.Missing || o.Changes != nil {
		t.Errorf("never: %+v", o)
	}
	if o := got[2]; o.Missing {
		t.Errorf("a table without a single row has nothing to analyse: %+v", o)
	}
	if o := got[3]; o.Locked != "ALL" {
		t.Errorf("locked: %+v", o)
	}
	if o := got[4]; o.Kind != adapters.StatsPartition || !o.Stale || *o.Changes != 7 || o.Unchanged {
		t.Errorf("partition: %+v", o)
	}
	if o := got[5]; o.Kind != adapters.StatsSubpartition || o.Name != "P1.S1" {
		t.Errorf("subpartition: %+v", o)
	}
	if o := got[6]; o.Kind != adapters.StatsIndex || o.Name != "I" || o.Changes != nil || !o.Unchanged {
		t.Errorf("index: %+v", o)
	}
}

// An index has no count of changes: it is as unchanged as its table. Otherwise every table that never
// changes would get an alert for its old index.
func TestAnIndexIsUnchangedWhenItsTableIs(t *testing.T) {
	at := func(table string) row {
		return row{"OWNER": "A", "TABLE_NAME": table, "LAST_ANALYZED": "2026-01-01 03:00:00", "NUM_ROWS": int64(10)}
	}
	index := func(table string) row { r := at(table); r["INDEX_NAME"] = "PK_" + table; return r }
	changes := []row{{"OWNER": "A", "TABLE_NAME": "BUSY", "CHANGES": int64(3)}}
	for _, complete := range []bool{true, false} { // false: the list of changes was cut, or cannot be read
		for _, o := range oracleObjects([]row{at("QUIET"), at("BUSY")}, nil, []row{index("QUIET"), index("BUSY"), index("NOT_LISTED")}, changes, complete, nil) {
			if want := o.Table != "A.BUSY"; o.Unchanged != want {
				t.Errorf("complete %v: %+v", complete, o)
			}
		}
	}
}

func TestPartsThatWereNeverUsedAreNotMissing(t *testing.T) {
	at := func(table, partition, sub, segment string) row {
		return row{"OWNER": "A", "TABLE_NAME": table, "PARTITION_NAME": partition, "SUBPARTITION_NAME": sub, "SEGMENT_CREATED": segment}
	}
	got := oracleObjects([]row{at("T", "", "", "N/A"), at("UNUSED", "", "", "N/A"), at("PLAIN", "", "", "YES")},
		[]row{at("T", "P1", "", ""), at("T", "P2", "", ""), at("T", "P1", "S1", ""), at("T", "P2", "S2", "NO"), at("UNUSED", "P1", "", "NO")}, nil, nil, true, nil)
	want := map[string]bool{"A.T ": true, "A.T P1": true, "A.T P1.S1": true, "A.T P2": false, "A.T P2.S2": false, "A.UNUSED ": false, "A.UNUSED P1": false, "A.PLAIN ": true}
	for _, o := range got {
		if missing, ok := want[o.Table+" "+o.Name]; !ok || o.Missing != missing {
			t.Errorf("%+v", o)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d objects", len(got))
	}
}

func TestRunsFromTheViews(t *testing.T) {
	r := oracleRun(row{
		"ID": int64(5), "OPERATION": "gather_table_stats", "TARGET": `"A"."T"."P1"`, "STATUS": "TIMED OUT", "STARTED": "2026-12-01 03:00:00", "ENDED": "2026-12-01 03:10:00", "SECONDS": "600.5",
		"NOTES": `<notes><params><param name="x" val="y"/></params><error>ORA-20000: Unable to analyze &quot;A&quot;</error></notes>`,
	}, adapters.RunFromGather)
	if r.Target != "A.T.P1" || r.Status != adapters.RunTimedOut || r.Seconds != 600 || r.Error != `ORA-20000: Unable to analyze "A"` || r.End == nil {
		t.Errorf("%+v", r)
	}
	if got := noteError(`<notes><params><error>ORA-01652: unable to extend temp segment`); got != "ORA-01652: unable to extend temp segment" {
		t.Errorf("notes that are cut off: %q", got)
	}
	j := jobRun(row{"STATUS": "FAILED", "STARTED": "2026-12-01 03:00:00", "SECONDS": int64(90)}, "ORA-01555: snapshot too old\nORA-06512: at line 1\n", int64(1555))
	if j.Error != "ORA-01555: snapshot too old" || j.End.Format(statsTimeFormat) != "2026-12-01 03:01:30" {
		t.Errorf("%+v", j)
	}
	if j := jobRun(row{"STATUS": "FAILED"}, "", int64(-1652)); j.Error != "ORA-01652" {
		t.Errorf("%+v", j)
	}
}

func TestJobsThatGatherStatistics(t *testing.T) {
	callers := []row{{"OWNER": "DWH", "NAME": "STATS_PKG"}, {"OWNER": "DWH", "NAME": "NIGHTLY"}}
	for action, want := range map[string]bool{
		"begin DBMS_STATS.gather_schema_stats('DWH'); end;": true,
		"begin stats_pkg.run_all; end;":                     true,
		`"DWH"."NIGHTLY"`:                                   true,
		"begin dwh.nightly(1); end;":                        true,
		"begin not_nightly; nightly_report; end;":           false,
		"begin other.stats_pkg.run; end;":                   false,
		"":                                                  false,
	} {
		if got := gathersStatistics(oracleJob{"DWH", "J", action}, callers); got != want {
			t.Errorf("%q: %v", action, got)
		}
	}
	if gathersStatistics(oracleJob{"OTHER", "J", "begin nightly; end;"}, callers) {
		t.Error("the procedure of another schema")
	}
	if got := likePattern(` dwh.stats_* `); got != `DWH.STATS\_%` {
		t.Error(got)
	}
}
