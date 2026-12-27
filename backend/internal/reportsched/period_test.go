// SPDX-License-Identifier: AGPL-3.0-only

package reportsched

import (
	"testing"
	"time"
)

func d(y int, m time.Month, day, h, min int) time.Time {
	return time.Date(y, m, day, h, min, 0, 0, time.UTC)
}

func TestNextRunWeekly(t *testing.T) {
	mon6 := Rule{Frequency: Weekly, Weekday: 1, HourUTC: 6} // Mondays 06:00
	cases := []struct{ after, want time.Time }{
		{d(2026, 10, 17, 12, 0), d(2026, 10, 19, 6, 0)}, // Saturday -> next Monday
		{d(2026, 10, 19, 5, 59), d(2026, 10, 19, 6, 0)}, // earlier the same Monday
		{d(2026, 10, 19, 6, 0), d(2026, 10, 26, 6, 0)},  // exactly at the time -> the following week (strictly after)
		{d(2026, 10, 19, 7, 0), d(2026, 10, 26, 6, 0)},
		{d(2026, 12, 28, 7, 0), d(2027, 1, 4, 6, 0)}, // across a year boundary
	}
	for _, c := range cases {
		if got := NextRun(mon6, c.after); !got.Equal(c.want) {
			t.Errorf("after %v: got %v want %v", c.after, got, c.want)
		}
	}
	sun := Rule{Frequency: Weekly, Weekday: 0, HourUTC: 23}
	if got := NextRun(sun, d(2026, 10, 17, 0, 0)); !got.Equal(d(2026, 10, 18, 23, 0)) {
		t.Errorf("sunday: %v", got)
	}
}

func TestNextRunMonthly(t *testing.T) {
	r := Rule{Frequency: Monthly, DayOfMonth: 1, HourUTC: 6}
	cases := []struct{ after, want time.Time }{
		{d(2026, 10, 17, 0, 0), d(2026, 11, 1, 6, 0)},
		{d(2026, 11, 1, 5, 0), d(2026, 11, 1, 6, 0)},
		{d(2026, 11, 1, 6, 0), d(2026, 12, 1, 6, 0)},
		{d(2026, 12, 15, 0, 0), d(2027, 1, 1, 6, 0)}, // December rolls into the next year
	}
	for _, c := range cases {
		if got := NextRun(r, c.after); !got.Equal(c.want) {
			t.Errorf("after %v: got %v want %v", c.after, got, c.want)
		}
	}
	r28 := Rule{Frequency: Monthly, DayOfMonth: 28, HourUTC: 0}
	if got := NextRun(r28, d(2026, 1, 31, 0, 0)); !got.Equal(d(2026, 2, 28, 0, 0)) { // February has a 28th
		t.Errorf("day 28 after Jan 31: %v", got)
	}
}

func TestPeriodsTileWithoutGapsOrOverlap(t *testing.T) {
	for _, freq := range []string{Weekly, Monthly} {
		rule := Rule{Frequency: freq, Weekday: 1, DayOfMonth: 1, HourUTC: 6}
		run := NextRun(rule, d(2025, 11, 20, 0, 0))
		prevTo := time.Time{}
		for i := 0; i < 60; i++ {
			from, to := Period(freq, run)
			if !to.After(from) {
				t.Fatalf("%s: empty period %v..%v", freq, from, to)
			}
			if !prevTo.IsZero() && !from.Equal(prevTo) {
				t.Fatalf("%s run %d: gap/overlap, previous ended %v, this starts %v", freq, i, prevTo, from)
			}
			if !to.Before(run) {
				t.Fatalf("%s: period must end before the run (%v >= %v)", freq, to, run)
			}
			prevTo = to
			run = NextRun(rule, run)
		}
	}
}

func TestPeriodValues(t *testing.T) {
	f, to := Period(Weekly, d(2026, 10, 19, 6, 0)) // Monday
	if !f.Equal(d(2026, 10, 12, 0, 0)) || !to.Equal(d(2026, 10, 19, 0, 0)) {
		t.Errorf("weekly: %v..%v", f, to)
	}
	f, to = Period(Monthly, d(2026, 1, 1, 6, 0))
	if !f.Equal(d(2025, 12, 1, 0, 0)) || !to.Equal(d(2026, 1, 1, 0, 0)) {
		t.Errorf("monthly across the year: %v..%v", f, to)
	}
	f, to = Period(Monthly, d(2026, 3, 15, 6, 0)) // a mid-month run still reports the previous calendar month
	if !f.Equal(d(2026, 2, 1, 0, 0)) || !to.Equal(d(2026, 3, 1, 0, 0)) {
		t.Errorf("monthly mid-month: %v..%v", f, to)
	}
}

func TestValidate(t *testing.T) {
	bad := []Rule{
		{Frequency: "daily"}, {Frequency: Weekly, Weekday: 7}, {Frequency: Weekly, Weekday: -1},
		{Frequency: Monthly, DayOfMonth: 0}, {Frequency: Monthly, DayOfMonth: 29}, {Frequency: Weekly, HourUTC: 24},
	}
	for _, r := range bad {
		if r.Validate() == nil {
			t.Errorf("%+v accepted", r)
		}
	}
	if (Rule{Frequency: Monthly, DayOfMonth: 28, HourUTC: 23}).Validate() != nil || (Rule{Frequency: Weekly, Weekday: 6}).Validate() != nil {
		t.Error("valid rule rejected")
	}
}
