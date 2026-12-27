// SPDX-License-Identifier: AGPL-3.0-only

package reportsched

import (
	"errors"
	"time"
)

const (
	Weekly  = "weekly"
	Monthly = "monthly"
)

// Rule says when a report runs, always in UTC so the schedule does not shift with
// daylight saving or the server's time zone.
type Rule struct {
	Frequency  string
	Weekday    int // 0 = Sunday .. 6 (weekly)
	DayOfMonth int // 1..28 (monthly); capped at 28 so every month has the day
	HourUTC    int
}

func (r Rule) Validate() error {
	if r.HourUTC < 0 || r.HourUTC > 23 {
		return errors.New("hour must be between 0 and 23 (UTC)")
	}
	switch r.Frequency {
	case Weekly:
		if r.Weekday < 0 || r.Weekday > 6 {
			return errors.New("weekday must be between 0 (Sunday) and 6")
		}
	case Monthly:
		if r.DayOfMonth < 1 || r.DayOfMonth > 28 {
			return errors.New("day of month must be between 1 and 28")
		}
	default:
		return errors.New("frequency must be weekly or monthly")
	}
	return nil
}

// NextRun is the first scheduled instant strictly after `after`.
func NextRun(r Rule, after time.Time) time.Time {
	after = after.UTC()
	switch r.Frequency {
	case Monthly:
		c := time.Date(after.Year(), after.Month(), r.DayOfMonth, r.HourUTC, 0, 0, 0, time.UTC)
		if !c.After(after) {
			c = time.Date(after.Year(), after.Month()+1, r.DayOfMonth, r.HourUTC, 0, 0, 0, time.UTC)
		}
		return c
	default: // weekly
		c := time.Date(after.Year(), after.Month(), after.Day(), r.HourUTC, 0, 0, 0, time.UTC)
		for int(c.Weekday()) != r.Weekday || !c.After(after) {
			c = c.AddDate(0, 0, 1)
		}
		return c
	}
}

// Period is the span a report run at `runAt` covers: the previous full week
// (the seven days before today, midnight to midnight) or the previous calendar
// month. It is always whole days, so consecutive reports neither overlap nor
// leave a gap. The range is [From, To).
func Period(freq string, runAt time.Time) (from, to time.Time) {
	runAt = runAt.UTC()
	today := time.Date(runAt.Year(), runAt.Month(), runAt.Day(), 0, 0, 0, 0, time.UTC)
	if freq == Monthly {
		to = time.Date(runAt.Year(), runAt.Month(), 1, 0, 0, 0, 0, time.UTC)
		return to.AddDate(0, -1, 0), to
	}
	return today.AddDate(0, 0, -7), today
}
