// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	driver "github.com/go-sql-driver/mysql"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// ReadStatistics implements adapters.StatisticsReader for the persistent statistics of InnoDB.
// MySQL and MariaDB count no changes and keep no list of past runs.
func (a *Adapter) ReadStatistics(ctx context.Context, want adapters.StatisticsRequest) (*adapters.StatisticsReport, error) {
	db, err := a.db.Conn(ctx) // one session, because of freshNumbers
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	defer db.Close()
	if err := freshNumbers(ctx, db); err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	report := &adapters.StatisticsReport{}
	settings, err := common.SelectMaps(ctx, db, `SELECT @@GLOBAL.innodb_stats_persistent AS persistent, @@GLOBAL.innodb_stats_auto_recalc AS recalc, CURRENT_USER() AS login`)
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	persistent, recalc, login := true, true, ""
	if len(settings) > 0 {
		persistent, recalc, login = common.Yes(settings[0]["persistent"]), common.Yes(settings[0]["recalc"]), common.Text(settings[0]["login"])
	}
	report.Settings = []adapters.StatisticsSetting{
		{Name: "innodb_stats_persistent", Value: onOff(persistent), Problem: !persistent},
		{Name: "innodb_stats_auto_recalc", Value: onOff(recalc), Problem: !recalc},
	}

	tables, cut, err := common.Listed(common.StatsObjectLimit, want.Watched, func(names []string) ([]map[string]interface{}, error) {
		more, args := "", []any(nil)
		if len(names) > 0 {
			more, args = common.InNames(`CONCAT(table_schema, '.', table_name)`, names, 1, func(int) string { return "?" })
			more = " AND " + more
		}
		return common.SelectMaps(ctx, db, `
		SELECT table_schema AS schema_name, table_name AS table_name, engine AS engine, table_rows AS table_rows, create_options AS create_options,
		       TIMESTAMPDIFF(SECOND, update_time, NOW()) AS changed_age
		FROM information_schema.tables
		WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'`+more+`
		ORDER BY table_rows DESC LIMIT `+fmt.Sprint(common.StatsObjectLimit+1), args...)
	}, func(row map[string]interface{}) string { return common.Text(row["table_name"]) })
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	if cut {
		report.Gaps = append(report.Gaps, adapters.StatisticsGap{Part: "truncated_tables", Partial: true})
	}

	stats, err := common.SelectMaps(ctx, db, `
		SELECT table_name AS table_name, TIMESTAMPDIFF(SECOND, last_update, NOW()) AS age, n_rows AS n_rows
		FROM mysql.innodb_table_stats WHERE database_name = DATABASE()`)
	readable := err == nil
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		gap := adapters.StatisticsGap{Part: "tables", Partial: true}
		if denied(err) {
			gap.Views = []string{"mysql.innodb_table_stats"}
			gap.Grants = []string{"GRANT SELECT ON mysql.innodb_table_stats TO " + quoteLogin(login) + ";"}
		} else {
			gap.Error = err.Error()
		}
		report.Gaps = append(report.Gaps, gap)
	}
	report.Objects = statsObjects(tables, stats, readable, persistent, recalc, time.Now())
	return report, nil
}

// freshNumbers keeps MySQL 8 from storing what information_schema.tables says about sizes and times:
// otherwise reading them writes them to a cache of the server for a day, which all sessions see. The
// setting is for this session only. It is the one statement that does not pass the read-only guard,
// and its text is fixed.
func freshNumbers(ctx context.Context, db *sql.Conn) error {
	_, err := db.ExecContext(ctx, `SET SESSION information_schema_stats_expiry = 0`)
	var e *driver.MySQLError
	if errors.As(err, &e) && e.Number == 1193 {
		return nil // unknown to MariaDB and MySQL 5.7, which have no such cache
	}
	return err
}

func onOff(on bool) string {
	if on {
		return "ON"
	}
	return "OFF"
}

func denied(err error) bool {
	var e *driver.MySQLError
	return errors.As(err, &e) && (e.Number == 1142 || e.Number == 1044 || e.Number == 1143)
}

// quoteLogin writes the user@host of CURRENT_USER() the way GRANT wants it.
func quoteLogin(login string) string {
	i := strings.LastIndex(login, "@")
	if i < 0 {
		return login
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	return quote(login[:i]) + "@" + quote(login[i+1:])
}

// splitPartition splits the name t#P#p1#SP#s1 of InnoDB (small letters in newer versions).
func splitPartition(name string) (table, partition string) {
	i := strings.Index(strings.ToLower(name), "#p#")
	if i < 0 {
		return name, ""
	}
	partition = name[i+3:]
	if j := strings.Index(strings.ToLower(partition), "#sp#"); j >= 0 {
		partition = partition[:j] + "." + partition[j+4:]
	}
	return name[:i], partition
}

func statsObjects(tables, stats []map[string]interface{}, readable, persistent, recalc bool, now time.Time) []adapters.StatisticsObject {
	type part struct {
		name string
		at   *time.Time
		rows *int64
	}
	parts := map[string][]part{}
	for _, row := range stats {
		table, partition := splitPartition(common.Text(row["table_name"]))
		parts[table] = append(parts[table], part{partition, common.AgeToTime(now, row["age"]), common.Whole(row["n_rows"])})
	}
	var out []adapters.StatisticsObject
	for _, row := range tables {
		table, options := common.Text(row["table_name"]), strings.ToLower(common.Text(row["create_options"]))
		name := common.Text(row["schema_name"]) + "." + table
		o := adapters.StatisticsObject{Table: name, Kind: adapters.StatsTable, NumRows: common.Whole(row["table_rows"]), Unchanged: true}
		innodb := strings.EqualFold(common.Text(row["engine"]), "InnoDB")
		// "Persistent" can be chosen for each table. Without it the statistics are only in memory,
		// and made again when the table is opened.
		kept := innodb && (persistent && !strings.Contains(options, "stats_persistent=0") || strings.Contains(options, "stats_persistent=1"))
		if !kept || !readable {
			out = append(out, o)
			continue
		}
		o.AutoOff = !recalc && !strings.Contains(options, "stats_auto_recalc=1") || strings.Contains(options, "stats_auto_recalc=0")
		found := parts[table]
		o.Missing = len(found) == 0
		changed := common.AgeToTime(now, row["changed_age"])
		var children []adapters.StatisticsObject
		for _, p := range found {
			if p.at != nil && (o.LastAnalyzed == nil || p.at.After(*o.LastAnalyzed)) {
				o.LastAnalyzed = p.at
			}
			if p.name != "" {
				children = append(children, adapters.StatisticsObject{Table: name, Kind: adapters.StatsPartition, Name: p.name, LastAnalyzed: p.at, NumRows: p.rows, Unchanged: true})
			}
		}
		if len(found) == 1 && found[0].name == "" {
			o.NumRows = found[0].rows
		}
		// The time of the last change is only known since the server was started.
		o.Unchanged = changed == nil || o.LastAnalyzed != nil && !changed.After(*o.LastAnalyzed)
		out = append(append(out, o), children...)
	}
	return out
}
