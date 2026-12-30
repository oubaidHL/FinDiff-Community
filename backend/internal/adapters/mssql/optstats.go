// SPDX-License-Identifier: AGPL-3.0-only

package mssql

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// smallTable is the number of changes before which SQL Server never renews statistics by itself.
const smallTable = 500

// ReadStatistics implements adapters.StatisticsReader. SQL Server keeps no list of past runs, only
// the time of the last one for each statistics object.
func (a *Adapter) ReadStatistics(ctx context.Context, want adapters.StatisticsRequest) (*adapters.StatisticsReport, error) {
	settings, err := common.SelectMaps(ctx, a.db, `
		SELECT compatibility_level, is_auto_update_stats_on, is_auto_create_stats_on, is_auto_update_stats_async_on
		FROM sys.databases WHERE database_id = DB_ID()`)
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	report := &adapters.StatisticsReport{}
	autoUpdate, level := true, int64(0)
	if len(settings) > 0 {
		row := settings[0]
		autoUpdate = common.Yes(row["is_auto_update_stats_on"])
		if l := common.Whole(row["compatibility_level"]); l != nil {
			level = *l
		}
		report.Settings = []adapters.StatisticsSetting{
			onOff("AUTO_UPDATE_STATISTICS", autoUpdate, true),
			onOff("AUTO_CREATE_STATISTICS", common.Yes(row["is_auto_create_stats_on"]), false),
			onOff("AUTO_UPDATE_STATISTICS_ASYNC", common.Yes(row["is_auto_update_stats_async_on"]), false),
		}
	}

	// dm_db_stats_properties answers nothing for a table that the login may not read, while
	// STATS_DATE does.
	limit := 3 * common.StatsObjectLimit
	rows, cut, err := common.Listed(limit, want.Watched, func(names []string) ([]map[string]interface{}, error) {
		more, args := "", []any(nil)
		if len(names) > 0 {
			more, args = common.InNames(`SCHEMA_NAME(o.schema_id) + '.' + o.name`, names, 1, func(i int) string { return fmt.Sprintf("@p%d", i) })
			more = " AND " + more
		}
		return common.SelectMaps(ctx, a.db, `
		SELECT TOP (`+fmt.Sprint(limit+1)+`)
		       SCHEMA_NAME(o.schema_id) AS schema_name, o.name AS table_name, r.table_rows, s.name AS stats_name,
		       s.no_recompute, s.is_incremental, s.auto_created, i.type AS index_type, CASE WHEN i.index_id IS NULL THEN 0 ELSE 1 END AS of_index,
		       DATEDIFF_BIG(second, COALESCE(p.last_updated, STATS_DATE(s.object_id, s.stats_id)), SYSDATETIME()) AS age,
		       p.rows AS stats_rows, p.modification_counter,
		       HAS_PERMS_BY_NAME(QUOTENAME(SCHEMA_NAME(o.schema_id)) + '.' + QUOTENAME(o.name), 'OBJECT', 'SELECT') AS readable
		FROM sys.objects o
		CROSS APPLY (SELECT SUM(pt.rows) AS table_rows FROM sys.partitions pt WHERE pt.object_id = o.object_id AND pt.index_id IN (0, 1)) r
		LEFT JOIN sys.stats s ON s.object_id = o.object_id
		LEFT JOIN sys.indexes i ON i.object_id = s.object_id AND i.index_id = s.stats_id
		OUTER APPLY sys.dm_db_stats_properties(s.object_id, s.stats_id) p
		WHERE o.type = 'U' AND o.is_ms_shipped = 0`+more+`
		ORDER BY r.table_rows DESC, o.object_id, s.stats_id`, args...)
	}, func(row map[string]interface{}) string {
		return common.Text(row["schema_name"]) + "." + common.Text(row["table_name"])
	})
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	if cut {
		report.Gaps = append(report.Gaps, adapters.StatisticsGap{Part: "truncated_tables", Partial: true})
	}
	objects, unreadable := statsObjects(rows, autoUpdate, level, time.Now())
	report.Objects = objects
	if unreadable {
		report.Gaps = append(report.Gaps, adapters.StatisticsGap{Part: "changes", Partial: true, Views: []string{"sys.dm_db_stats_properties"}, Grants: []string{"GRANT SELECT ON [schema].[table] TO [login];"}})
	}
	return report, nil
}

func onOff(name string, on, needed bool) adapters.StatisticsSetting {
	value := "OFF"
	if on {
		value = "ON"
	}
	return adapters.StatisticsSetting{Name: name, Value: value, Problem: needed && !on}
}

// updateLimit is the number of changes after which SQL Server renews statistics by itself. From
// compatibility level 130 on, large tables have a lower one.
func updateLimit(rows, level int64) int64 {
	if rows <= smallTable {
		return smallTable
	}
	limit := float64(smallTable) + 0.2*float64(rows)
	if level >= 130 {
		limit = min(limit, math.Sqrt(1000*float64(rows)))
	}
	return int64(limit)
}

// statsObjects makes one object for each table, followed by its statistics. The table shows its
// newest gathering and its worst state. unreadable: some change counters are hidden from the login.
func statsObjects(rows []map[string]interface{}, autoUpdate bool, level int64, now time.Time) (out []adapters.StatisticsObject, unreadable bool) {
	table := -1
	for _, row := range rows {
		name := common.Text(row["schema_name"]) + "." + common.Text(row["table_name"])
		tableRows := common.Whole(row["table_rows"])
		if table < 0 || out[table].Table != name {
			table = len(out)
			out = append(out, adapters.StatisticsObject{Table: name, Kind: adapters.StatsTable, NumRows: tableRows, Unchanged: true, AutoOff: !autoUpdate})
		}
		if row["stats_name"] == nil {
			continue // SQL Server makes statistics when a query first needs them
		}
		if t := common.Text(row["index_type"]); t == "5" || t == "6" {
			continue // a columnstore index describes itself: its statistics are empty and are never gathered
		}
		o := adapters.StatisticsObject{
			Table: name, Kind: adapters.StatsColumns, Name: common.Text(row["stats_name"]),
			LastAnalyzed: common.AgeToTime(now, row["age"]), NumRows: common.Whole(row["stats_rows"]),
			Changes: common.Whole(row["modification_counter"]), AutoOff: !autoUpdate || common.Yes(row["no_recompute"]),
			Incremental: common.Yes(row["is_incremental"]),
		}
		if common.Yes(row["of_index"]) {
			o.Kind = adapters.StatsIndex
		}
		if !common.Yes(row["readable"]) {
			unreadable = true
		}
		var size int64
		if tableRows != nil {
			size = *tableRows
		}
		// The statistics of an index made on an empty table are filled by the first query that needs them.
		o.Missing = o.LastAnalyzed == nil && size > 0 && (size >= smallTable || o.AutoOff)
		o.Unchanged = o.Changes == nil || *o.Changes == 0
		if o.Changes != nil && !o.Missing {
			limit := updateLimit(size, level)
			o.StaleAfter = &limit
			// SQL Server made these for one query and renews them when a query needs them again.
			// Until then they may stay behind for ever without harm.
			waiting := common.Yes(row["auto_created"]) && !o.AutoOff
			o.Stale = *o.Changes > limit && !waiting
		}
		out = append(out, o)

		t := &out[table]
		if o.LastAnalyzed != nil && (t.LastAnalyzed == nil || o.LastAnalyzed.After(*t.LastAnalyzed)) {
			t.LastAnalyzed = o.LastAnalyzed
		}
		if o.Changes != nil && (t.Changes == nil || *o.Changes > *t.Changes) {
			t.Changes, t.StaleAfter = o.Changes, o.StaleAfter
		}
		t.Unchanged = t.Unchanged && o.Unchanged
		t.Incremental = t.Incremental || o.Incremental
	}
	return out, unreadable
}
