// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// ReadStatistics implements adapters.StatisticsReader. PostgreSQL keeps no list of past runs, only
// the time of the last one for each table. Needs version 12 or newer.
func (a *Adapter) ReadStatistics(ctx context.Context, _ time.Time, _ []string) (*adapters.StatisticsReport, error) {
	// The time of the last ANALYZE is lost when the counters are reset or the server crashed. The
	// statistics are still there then, so pg_stats is asked before a table is called unanalysed. It
	// shows only the tables that the login may read.
	rows, err := common.SelectMaps(ctx, a.db, `
		SELECT n.nspname AS schema_name, c.relname AS table_name, c.relkind::text AS kind, c.reltuples::float8 AS reltuples,
		       EXTRACT(EPOCH FROM now() - GREATEST(s.last_analyze, s.last_autoanalyze))::bigint AS age,
		       s.n_mod_since_analyze AS changes, s.n_live_tup AS live, CASE WHEN GREATEST(s.last_analyze, s.last_autoanalyze) IS NULL AND c.relkind <> 'p' THEN pg_relation_size(c.oid) > 0 END AS has_pages,
		       pn.nspname AS parent_schema, pc.relname AS parent_name,
		       CASE WHEN GREATEST(s.last_analyze, s.last_autoanalyze) IS NOT NULL THEN true
		            WHEN NOT has_table_privilege(c.oid, 'SELECT') THEN NULL
		            ELSE EXISTS (SELECT 1 FROM pg_stats ps WHERE ps.schemaname = n.nspname AND ps.tablename = c.relname) END AS has_stats,
		       CASE WHEN c.relkind = 'p' THEN EXISTS (
		            SELECT 1 FROM pg_partition_tree(c.oid) t WHERE t.isleaf AND pg_relation_size(t.relid) > 0) END AS parts_have_rows,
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
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg\_toast%'
		ORDER BY c.relispartition, s.n_mod_since_analyze DESC NULLS LAST, c.reltuples DESC
		LIMIT `+fmt.Sprint(2*common.StatsObjectLimit+1))
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	report := &adapters.StatisticsReport{}
	if len(rows) > 2*common.StatsObjectLimit {
		rows = rows[:2*common.StatsObjectLimit]
		report.Gaps = append(report.Gaps, adapters.StatisticsGap{Part: "truncated_tables", Partial: true})
	}
	now := time.Now()
	for _, row := range rows {
		report.Objects = append(report.Objects, statsObject(row, now))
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
	return report, nil
}

func statsObject(row map[string]interface{}, now time.Time) adapters.StatisticsObject {
	name := common.Text(row["schema_name"]) + "." + common.Text(row["table_name"])
	o := adapters.StatisticsObject{
		Table: name, Kind: adapters.StatsTable, LastAnalyzed: common.AgeToTime(now, row["age"]),
		Changes: common.Whole(row["changes"]), AutoOff: isOff(common.Text(row["own_enabled"])),
	}
	if parent := common.Text(row["parent_name"]); parent != "" {
		o.Table, o.Kind, o.Name = common.Text(row["parent_schema"])+"."+parent, adapters.StatsPartition, name
	}
	if n := common.Whole(row["reltuples"]); n != nil && *n >= 0 { // -1: never counted
		o.NumRows = n
	}

	partitioned := common.Text(row["kind"]) == "p"
	known := row["has_stats"] != nil
	if partitioned {
		// The changes are counted on the partitions. Autovacuum never analyses the parent: somebody has to.
		o.Changes = nil
		o.Missing = known && !common.Yes(row["has_stats"]) && common.Yes(row["parts_have_rows"])
		return o
	}
	live := common.Whole(row["live"])
	o.Missing = known && !common.Yes(row["has_stats"]) && (common.Yes(row["has_pages"]) || live != nil && *live > 0)
	if o.Changes != nil {
		o.Unchanged = *o.Changes == 0
		limit := analyzeLimit(row, o.NumRows)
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
