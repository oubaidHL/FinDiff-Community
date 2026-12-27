// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// DashDay is one UTC day of diff activity.
type DashDay struct {
	Date   string `json:"date"`
	Insert int    `json:"insert"`
	Update int    `json:"update"`
	Delete int    `json:"delete"`
}

// DashDatabase is the health summary of one monitored database.
type DashDatabase struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Engine          string     `json:"engine_type"`
	Active          bool       `json:"is_active"`
	IntervalSeconds int        `json:"interval_seconds"`
	CreatedAt       time.Time  `json:"created_at"`
	LastScanAt      *time.Time `json:"last_scan_at"`
	ScanErrors24h   int        `json:"scan_errors_24h"`
	LastScanError   string     `json:"last_scan_error,omitempty"`
	Changes24h      int        `json:"changes_24h"`
	ChangesPrev24h  int        `json:"changes_prev_24h"`
	Schema7d        int        `json:"schema_changes_7d"`
	Anomalies7d     int        `json:"anomalies_7d"`
	Daily           []DashDay  `json:"daily"`
}

type DashTable struct {
	DatabaseID   string `json:"database_id"`
	DatabaseName string `json:"database_name"`
	Table        string `json:"table"`
	Changes      int    `json:"changes"`
}

type DashChange struct {
	ID           string    `json:"id"`
	DatabaseID   string    `json:"database_id"`
	DatabaseName string    `json:"database_name"`
	Table        string    `json:"table"`
	ChangeType   string    `json:"change_type"`
	PrimaryKey   string    `json:"primary_key"`
	DetectedAt   time.Time `json:"detected_at"`
}

type Dashboard struct {
	Databases []DashDatabase `json:"databases"`
	TopTables []DashTable    `json:"top_tables"`
	Recent    []DashChange   `json:"recent"`
	Days      int            `json:"days"`
}

// parseSQLTime reads the text SQLite gives back for an aggregate (MAX(...) loses the column's
// DATETIME type), in any of the forms this app and SQLite write.
func parseSQLTime(s string) (time.Time, bool) {
	for _, l := range []string{"2006-01-02 15:04:05.999999999 -0700 MST", "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999 -07:00", time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// DashboardData gathers everything the dashboard shows in a handful of grouped queries, so the
// page does not pull a thousand events per database to count them in the browser.
func (s *Store) DashboardData(ctx context.Context, days int, now time.Time) (*Dashboard, error) {
	if days < 1 || days > 90 {
		days = 14
	}
	now = now.UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(days - 1))
	h24, h48, d7 := now.Add(-24*time.Hour), now.Add(-48*time.Hour), now.AddDate(0, 0, -7)

	dbs, err := s.ListMonitoredDatabases(ctx)
	if err != nil {
		return nil, err
	}
	out := &Dashboard{Days: days, Databases: make([]DashDatabase, 0, len(dbs)), TopTables: []DashTable{}, Recent: []DashChange{}}
	byID := map[string]*DashDatabase{}
	for _, d := range dbs {
		dd := DashDatabase{ID: d.ID, Name: d.Name, Engine: d.EngineType, Active: d.IsActive, IntervalSeconds: d.SnapshotIntervalSeconds, CreatedAt: d.CreatedAt, Daily: make([]DashDay, days)}
		for i := range dd.Daily {
			dd.Daily[i].Date = dayStart.AddDate(0, 0, i).Format("2006-01-02")
		}
		out.Databases = append(out.Databases, dd)
	}
	for i := range out.Databases {
		byID[out.Databases[i].ID] = &out.Databases[i]
	}

	// per database, per day, per kind
	rows, err := s.db.QueryContext(ctx, `
		SELECT database_id, substr(detected_at, 1, 10), change_type, COUNT(*)
		FROM diff_events WHERE detected_at >= ? GROUP BY 1, 2, 3`, dayStart)
	if err != nil {
		return nil, fmt.Errorf("dashboard activity: %w", err)
	}
	for rows.Next() {
		var id, day, kind string
		var n int
		if err := rows.Scan(&id, &day, &kind, &n); err != nil {
			rows.Close()
			return nil, err
		}
		d := byID[id]
		if d == nil {
			continue
		}
		for i := range d.Daily {
			if d.Daily[i].Date != day {
				continue
			}
			switch kind {
			case "INSERT":
				d.Daily[i].Insert += n
			case "UPDATE":
				d.Daily[i].Update += n
			case "DELETE":
				d.Daily[i].Delete += n
			}
		}
	}
	rows.Close()

	// the last 24 hours and the 24 before them, to show a trend
	rows, err = s.db.QueryContext(ctx, `
		SELECT database_id,
		       SUM(CASE WHEN detected_at >= ? THEN 1 ELSE 0 END),
		       SUM(CASE WHEN detected_at < ? THEN 1 ELSE 0 END)
		FROM diff_events WHERE detected_at >= ? GROUP BY 1`, h24, h24, h48)
	if err != nil {
		return nil, fmt.Errorf("dashboard trend: %w", err)
	}
	for rows.Next() {
		var id string
		var cur, prev int
		if err := rows.Scan(&id, &cur, &prev); err != nil {
			rows.Close()
			return nil, err
		}
		if d := byID[id]; d != nil {
			d.Changes24h, d.ChangesPrev24h = cur, prev
		}
	}
	rows.Close()

	count7d := func(table string, set func(d *DashDatabase, n int)) error {
		r, err := s.db.QueryContext(ctx, `SELECT database_id, COUNT(*) FROM `+table+` WHERE detected_at >= ? GROUP BY 1`, d7)
		if err != nil {
			return fmt.Errorf("dashboard %s: %w", table, err)
		}
		defer r.Close()
		for r.Next() {
			var id string
			var n int
			if err := r.Scan(&id, &n); err != nil {
				return err
			}
			if d := byID[id]; d != nil {
				set(d, n)
			}
		}
		return r.Err()
	}
	if err := count7d("schema_changes", func(d *DashDatabase, n int) { d.Schema7d = n }); err != nil {
		return nil, err
	}
	if err := count7d("anomalies", func(d *DashDatabase, n int) { d.Anomalies7d = n }); err != nil {
		return nil, err
	}

	// A database whose monitored tables all have a longer interval of their own is not late.
	rows, err = s.db.QueryContext(ctx, `
		SELECT m.database_id, MIN(COALESCE(m.snapshot_interval_seconds, d.snapshot_interval_seconds))
		FROM table_mappings m JOIN monitored_databases d ON d.id = m.database_id
		WHERE m.is_monitored = 1 GROUP BY 1`)
	if err != nil {
		return nil, fmt.Errorf("dashboard intervals: %w", err)
	}
	for rows.Next() {
		var id string
		var seconds int
		if err := rows.Scan(&id, &seconds); err != nil {
			rows.Close()
			return nil, err
		}
		if d := byID[id]; d != nil {
			d.IntervalSeconds = max(d.IntervalSeconds, seconds)
		}
	}
	rows.Close()

	// scans: when the last one finished, and whether recent ones failed
	rows, err = s.db.QueryContext(ctx, `SELECT database_id, MAX(finished_at) FROM scan_runs GROUP BY 1`)
	if err != nil {
		return nil, fmt.Errorf("dashboard scans: %w", err)
	}
	for rows.Next() {
		var id string
		var at *string
		if err := rows.Scan(&id, &at); err != nil {
			rows.Close()
			return nil, err
		}
		if d := byID[id]; d != nil && at != nil {
			if t, ok := parseSQLTime(*at); ok {
				d.LastScanAt = &t
			}
		}
	}
	rows.Close()
	rows, err = s.db.QueryContext(ctx, `
		SELECT database_id, error_message FROM scan_runs
		WHERE error_message IS NOT NULL AND error_message != '' AND finished_at >= ?
		ORDER BY finished_at DESC`, h24)
	if err != nil {
		return nil, fmt.Errorf("dashboard scan errors: %w", err)
	}
	for rows.Next() {
		var id, msg string
		if err := rows.Scan(&id, &msg); err != nil {
			rows.Close()
			return nil, err
		}
		if d := byID[id]; d != nil {
			d.ScanErrors24h++
			if d.LastScanError == "" { // newest first
				d.LastScanError = msg
			}
		}
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `
		SELECT database_id, table_name, COUNT(*) AS n FROM diff_events WHERE detected_at >= ?
		GROUP BY 1, 2 ORDER BY n DESC, 2 LIMIT 8`, d7)
	if err != nil {
		return nil, fmt.Errorf("dashboard top tables: %w", err)
	}
	for rows.Next() {
		var t DashTable
		if err := rows.Scan(&t.DatabaseID, &t.Table, &t.Changes); err != nil {
			rows.Close()
			return nil, err
		}
		if d := byID[t.DatabaseID]; d != nil {
			t.DatabaseName = d.Name
			out.TopTables = append(out.TopTables, t)
		}
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `
		SELECT id, database_id, table_name, change_type, COALESCE(row_primary_key, ''), detected_at
		FROM diff_events ORDER BY detected_at DESC LIMIT 8`)
	if err != nil {
		return nil, fmt.Errorf("dashboard recent: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c DashChange
		if err := rows.Scan(&c.ID, &c.DatabaseID, &c.Table, &c.ChangeType, &c.PrimaryKey, &c.DetectedAt); err != nil {
			return nil, err
		}
		if d := byID[c.DatabaseID]; d != nil {
			c.DatabaseName = d.Name
		}
		out.Recent = append(out.Recent, c)
	}
	sort.SliceStable(out.Databases, func(i, j int) bool { return out.Databases[i].Name < out.Databases[j].Name })
	return out, rows.Err()
}
