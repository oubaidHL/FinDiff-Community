// SPDX-License-Identifier: AGPL-3.0-only

package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// ReadStatistics implements adapters.StatisticsReader. SQLite only has the table sqlite_stat1, which
// ANALYZE fills and which holds no date.
func (a *Adapter) ReadStatistics(ctx context.Context, _ time.Time, _ []string) (*adapters.StatisticsReport, error) {
	tables, err := common.SelectMaps(ctx, a.db, `
		SELECT t.name AS name, t.name = 'sqlite_stat1' AS is_stat,
		       EXISTS (SELECT 1 FROM sqlite_master i WHERE i.type = 'index' AND i.tbl_name = t.name) AS indexed
		FROM sqlite_master t WHERE t.type = 'table' AND (t.name = 'sqlite_stat1' OR t.name NOT LIKE 'sqlite\_%' ESCAPE '\')
		ORDER BY t.name`)
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	report := &adapters.StatisticsReport{}
	present := false
	rowsOf := map[string]*int64{}
	for _, t := range tables {
		if !common.Yes(t["is_stat"]) {
			continue
		}
		present = true
		stats, err := common.SelectMaps(ctx, a.db, `SELECT tbl, stat FROM sqlite_stat1`)
		if err != nil {
			return nil, fmt.Errorf("reading the statistics: %w", err)
		}
		for _, s := range stats { // the first number of stat is the number of rows
			first, _, _ := strings.Cut(common.Text(s["stat"]), " ")
			rowsOf[common.Text(s["tbl"])] = common.Whole(first)
		}
	}
	value := "missing"
	if present {
		value = "present"
	}
	report.Settings = []adapters.StatisticsSetting{{Name: "sqlite_stat1", Value: value, Problem: !present}}
	for _, t := range tables {
		if common.Yes(t["is_stat"]) {
			continue
		}
		name := common.Text(t["name"])
		rows, analyzed := rowsOf[name]
		// The statistics are about indexes: a table without one has nothing to choose between. ANALYZE
		// writes nothing about an empty table.
		missing := !analyzed && common.Yes(t["indexed"])
		if missing {
			some, err := common.SelectMaps(ctx, a.db, `SELECT 1 FROM `+quoteIdent(name)+` LIMIT 1`)
			if err != nil {
				return nil, fmt.Errorf("reading the statistics: %w", err)
			}
			missing = len(some) > 0
		}
		report.Objects = append(report.Objects, adapters.StatisticsObject{Table: name, Kind: adapters.StatsTable, NumRows: rows, Missing: missing})
	}
	return report, nil
}
