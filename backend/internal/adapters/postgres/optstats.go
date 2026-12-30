// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// ReadStatistics implements adapters.StatisticsReader. PostgreSQL keeps no list of past runs, only
// the time of the last one for each table. Needs version 12 or newer.
func (a *Adapter) ReadStatistics(ctx context.Context, want adapters.StatisticsRequest) (*adapters.StatisticsReport, error) {
	// The time of the last ANALYZE is lost when the counters are reset or the server crashed. The
	// statistics are still there then, so pg_stats is asked before a table is called unanalysed. It
	// shows only the tables that the login may read. Nothing here may lock a table, not even
	// pg_relation_size or pg_partition_tree: that would wait for a VACUUM FULL or ALTER TABLE.
	limit := 2 * common.StatsObjectLimit
	rows, cut, err := common.Listed(limit, want.Watched, func(names []string) ([]map[string]interface{}, error) {
		more, args := "", []any(nil)
		if len(names) > 0 {
			mark := func(i int) string { return fmt.Sprintf("$%d", i) }
			own, values := common.InNames(`n.nspname || '.' || c.relname`, names, 1, mark)
			root, _ := common.InNames(`pn.nspname || '.' || pc.relname`, names, 1, mark)
			more, args = " AND ("+own+" OR "+root+")", values
		}
		return common.SelectMaps(ctx, a.db, `
		SELECT c.oid::bigint AS id, (SELECT i.inhparent::bigint FROM pg_inherits i WHERE c.relispartition AND i.inhrelid = c.oid) AS parent_id,
		       n.nspname AS schema_name, c.relname AS table_name, c.relkind::text AS kind, c.reltuples::float8 AS reltuples,
		       EXTRACT(EPOCH FROM now() - GREATEST(s.last_analyze, s.last_autoanalyze))::bigint AS age,
		       s.n_mod_since_analyze AS changes, s.n_live_tup AS live,
		       pn.nspname AS parent_schema, pc.relname AS parent_name,
		       CASE WHEN GREATEST(s.last_analyze, s.last_autoanalyze) IS NOT NULL THEN true
		            WHEN NOT has_table_privilege(c.oid, 'SELECT') THEN NULL
		            ELSE EXISTS (SELECT 1 FROM pg_stats ps WHERE ps.schemaname = n.nspname AND ps.tablename = c.relname) END AS has_stats,
		       (SELECT option_value FROM pg_options_to_table(c.reloptions) WHERE option_name = 'autovacuum_enabled') AS own_enabled,
		       (SELECT option_value FROM pg_options_to_table(c.reloptions) WHERE option_name = 'autovacuum_analyze_threshold') AS own_threshold,
		       (SELECT option_value FROM pg_options_to_table(c.reloptions) WHERE option_name = 'autovacuum_analyze_scale_factor') AS own_factor,
		       current_setting('autovacuum_analyze_threshold') AS threshold,
		       current_setting('autovacuum_analyze_scale_factor') AS factor
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_stat_all_tables s ON s.relid = c.oid
		LEFT JOIN pg_class pc ON c.relispartition AND pc.oid = pg_partition_root(c.oid)
		LEFT JOIN pg_namespace pn ON pn.oid = pc.relnamespace
		WHERE c.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg\_toast%'`+more+`
		ORDER BY c.relispartition, s.n_mod_since_analyze DESC NULLS LAST, c.reltuples DESC
		LIMIT `+fmt.Sprint(limit+1), args...)
	}, func(row map[string]interface{}) string { return common.Text(row["id"]) })
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	report := &adapters.StatisticsReport{}
	if cut {
		report.Gaps = append(report.Gaps, adapters.StatisticsGap{Part: "truncated_tables", Partial: true})
	}
	settings, err := common.SelectMaps(ctx, a.db, `SELECT current_setting('autovacuum') AS autovacuum, current_setting('track_counts') AS track_counts`)
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	for _, name := range []string{"autovacuum", "track_counts"} {
		if len(settings) > 0 {
			value := common.Text(settings[0][name])
			report.Settings = append(report.Settings, adapters.StatisticsSetting{Name: name, Value: value, Problem: value == "off"})
		}
	}
	automatic := !slices.ContainsFunc(report.Settings, func(s adapters.StatisticsSetting) bool { return s.Problem })
	report.Objects = statsObjects(rows, automatic, time.Now())
	return report, nil
}

// statsObjects makes one object for each table and partition. automatic: autovacuum runs.
func statsObjects(rows []map[string]interface{}, automatic bool, now time.Time) []adapters.StatisticsObject {
	out := make([]adapters.StatisticsObject, len(rows))
	parentOf := map[string]string{}
	at := map[string]int{}
	for i, row := range rows {
		out[i] = statsObject(row, automatic, now)
		id := common.Text(row["id"])
		at[id], parentOf[id] = i, common.Text(row["parent_id"])
	}

	// A partitioned table has no rows and no changes of its own: its partitions tell.
	inside, changed := make([]int64, len(rows)), make([]bool, len(rows))
	for i, row := range rows {
		if common.Text(row["kind"]) == "p" {
			continue
		}
		for id := parentOf[common.Text(row["id"])]; id != ""; id = parentOf[id] {
			p, ok := at[id]
			if !ok {
				break
			}
			inside[p] += knownRows(row)
			// Autovacuum analyses a partition only after changes, and the count starts again then.
			later := out[i].LastAnalyzed != nil && out[p].LastAnalyzed != nil && out[i].LastAnalyzed.Sub(*out[p].LastAnalyzed) > 24*time.Hour
			changed[p] = changed[p] || !out[i].Unchanged || later
		}
	}
	for i, row := range rows {
		if common.Text(row["kind"]) != "p" {
			continue
		}
		// Autovacuum never analyses the parent: somebody has to.
		out[i].Missing = row["has_stats"] != nil && !common.Yes(row["has_stats"]) && inside[i] > analyzeLimit(row, &inside[i])
		out[i].Unchanged = !changed[i]
	}
	return out
}

// knownRows is the number of rows as far as the counters know, without touching the table.
func knownRows(row map[string]interface{}) int64 {
	var n int64
	for _, key := range []string{"reltuples", "live", "changes"} {
		if v := common.Whole(row[key]); v != nil {
			n = max(n, *v)
		}
	}
	return n
}

func statsObject(row map[string]interface{}, automatic bool, now time.Time) adapters.StatisticsObject {
	name := common.Text(row["schema_name"]) + "." + common.Text(row["table_name"])
	o := adapters.StatisticsObject{
		Table: name, Kind: adapters.StatsTable, LastAnalyzed: common.AgeToTime(now, row["age"]),
		Changes: common.Whole(row["changes"]), AutoOff: isOff(common.Text(row["own_enabled"])), Unchanged: true,
	}
	if parent := common.Text(row["parent_name"]); parent != "" {
		o.Table, o.Kind, o.Name = common.Text(row["parent_schema"])+"."+parent, adapters.StatsPartition, name
	}
	if n := common.Whole(row["reltuples"]); n != nil && *n >= 0 { // -1: never counted
		o.NumRows = n
	}
	if common.Text(row["kind"]) == "p" {
		o.Changes = nil
		return o
	}
	limit := analyzeLimit(row, o.NumRows)
	// Autovacuum leaves a small table alone until enough rows were changed in it. That is no problem,
	// unless nobody will ever come by.
	size, least := knownRows(row), limit
	if o.AutoOff || !automatic {
		least = 0
	}
	o.Missing = row["has_stats"] != nil && !common.Yes(row["has_stats"]) && size > least
	if o.Changes != nil {
		o.Unchanged = *o.Changes == 0
		o.StaleAfter = &limit
		o.Stale = !o.Missing && *o.Changes > limit
	}
	return o
}

func isOff(v string) bool {
	switch v {
	case "false", "off", "no", "0":
		return true
	}
	return false
}

// analyzeLimit is the number of changes after which autovacuum analyses a table.
func analyzeLimit(row map[string]interface{}, tuples *int64) int64 {
	number := func(own, general string) float64 {
		for _, key := range []string{own, general} {
			if f, err := strconv.ParseFloat(common.Text(row[key]), 64); err == nil && f >= 0 {
				return f
			}
		}
		return 0
	}
	limit := number("own_threshold", "threshold")
	if tuples != nil {
		limit += number("own_factor", "factor") * float64(*tuples)
	}
	return int64(limit)
}
