// SPDX-License-Identifier: AGPL-3.0-only

// Package statswatch watches the optimizer statistics of the monitored databases: whether they are
// old, stale, missing or locked, and whether the runs that gather them fail, take too long or do not
// take place. It only reads. It never gathers, locks or flushes statistics.
package statswatch

import (
	"encoding/json"
	"errors"
	"strings"
)

// Settings of one database. A number of 0 switches its rule off.
type Settings struct {
	Enabled         bool     `json:"enabled"`
	IntervalMinutes int      `json:"interval_minutes"`
	LargeRows       int64    `json:"large_rows"`   // a table with this many rows is judged even if it is not watched
	MaxAgeDays      int      `json:"max_age_days"` // STATS_OLD
	GraceHours      int      `json:"grace_hours"`  // how long stale or missing statistics may wait for the next run
	Stale           bool     `json:"stale"`
	Missing         bool     `json:"missing"`
	Locked          bool     `json:"locked"`
	Failed          bool     `json:"failed"`
	Slow            bool     `json:"slow"`
	NoRunHours      int      `json:"no_run_hours"` // STATS_NO_RECENT_RUN, only for engines that keep a list of runs
	Jobs            []string `json:"jobs"`         // extra scheduler jobs, OWNER.NAME with * for anything
}

// DefaultSettings leaves room for one missed night: the usual run is daily.
func DefaultSettings(engine string) Settings {
	return Settings{
		Enabled: true, IntervalMinutes: 360, LargeRows: 1_000_000, MaxAgeDays: 30, GraceHours: 48,
		Stale: true, Missing: engine != "sqlite", // hardly anybody runs ANALYZE on a SQLite file
		Locked: true, Failed: true, Slow: true, NoRunHours: 48, Jobs: []string{},
	}
}

func parseSettings(engine, raw string) Settings {
	s := DefaultSettings(engine)
	if raw != "" && json.Unmarshal([]byte(raw), &s) != nil {
		return DefaultSettings(engine)
	}
	if s.Jobs == nil {
		s.Jobs = []string{}
	}
	return s
}

func (s *Settings) validate() error {
	switch {
	case s.IntervalMinutes < 15 || s.IntervalMinutes > 7*24*60:
		return errors.New("the statistics are checked every 15 minutes at the most and every 7 days at the least")
	case s.LargeRows < 1:
		return errors.New("a large table has at least 1 row")
	case s.MaxAgeDays < 0 || s.MaxAgeDays > 3650:
		return errors.New("the age must be between 0 and 3650 days")
	case s.GraceHours < 0 || s.GraceHours > 24*365:
		return errors.New("the waiting time must be between 0 and 8760 hours")
	case s.NoRunHours < 0 || s.NoRunHours > 24*28:
		return errors.New("the time without a run must be between 0 and 672 hours") // Oracle keeps the runs for 31 days
	case len(s.Jobs) > 50:
		return errors.New("name at most 50 jobs")
	}
	jobs := []string{}
	for _, j := range s.Jobs {
		if j = strings.TrimSpace(j); j == "" {
			continue
		}
		if len(j) > 300 || strings.Trim(j, "*.% ") == "" {
			return errors.New("write a job as OWNER.NAME; * stands for any text, but not for everything")
		}
		jobs = append(jobs, j)
	}
	s.Jobs = jobs
	return nil
}
