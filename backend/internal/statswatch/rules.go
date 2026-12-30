// SPDX-License-Identifier: AGPL-3.0-only

package statswatch

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/anomaly"
)

// Kinds of findings; they are the change_type of the alerts.
const (
	KindOld      = "STATS_OLD"
	KindStale    = "STATS_STALE"
	KindMissing  = "STATS_MISSING"
	KindLocked   = "STATS_LOCKED"
	KindAutoOff  = "STATS_AUTO_OFF"
	KindFailed   = "STATS_GATHER_FAILED"
	KindSlow     = "STATS_GATHER_SLOW"
	KindNoRun    = "STATS_NO_RECENT_RUN"
	minRuns      = 5                      // earlier runs that are needed to say how long one usually takes
	slowFloor    = 5 * time.Minute        // a run that is shorter is never too long
	failedWindow = 7 * 24 * time.Hour     // an older failure that nobody repeated was a one-off
	runsWindow   = 30 * 24 * time.Hour    // how far back the runs are read
	namesShown   = 5                      // partitions and indexes named in one text
	dateFormat   = "2006-01-02 15:04 UTC" // in alerts
)

// Kinds lists every kind that can be silenced.
var Kinds = []string{KindOld, KindStale, KindMissing, KindLocked, KindAutoOff, KindFailed, KindSlow, KindNoRun}

type finding struct {
	Key, Kind      string
	Subject        string // table or job, "" for the whole database
	Table          string // the table it is about, if any
	Seen, Expected string
	Wait           time.Duration // how long it may stay like this before anybody is told

	// Each part of a table has its own wait and its own alert. say describes some of them.
	Parts []adapters.StatisticsObject
	say   func([]adapters.StatisticsObject) string
}

// evaluate is the whole judgement, without any side effect. watched holds the tables that FinDiff
// monitors; other tables count when they are large.
func evaluate(engine string, r *adapters.StatisticsReport, set Settings, watched map[string]bool, now time.Time) []finding {
	var out []finding
	globallyOff := false
	if engine != "oracle" && engine != "sqlite" {
		// Oracle's automatic job is often switched off on purpose, in favour of an own one: there the
		// missing run is what counts.
		for _, s := range r.Settings {
			if !s.Problem {
				continue
			}
			globallyOff = true
			if set.Locked {
				out = append(out, finding{Key: KindAutoOff + "|" + s.Name, Kind: KindAutoOff,
					Seen: fmt.Sprintf("%s is %s: the database does not renew statistics by itself.", s.Name, s.Value), Expected: s.Name + " is ON."})
			}
		}
	}

	byTable := map[string][]adapters.StatisticsObject{}
	var tables []string
	for _, o := range r.Objects {
		if _, seen := byTable[o.Table]; !seen {
			tables = append(tables, o.Table)
		}
		byTable[o.Table] = append(byTable[o.Table], o)
	}
	sort.Strings(tables)
	for _, t := range tables {
		if isWatched(t, byTable[t], watched) || size(byTable[t]) >= set.LargeRows {
			out = append(out, judgeTable(t, byTable[t], set, globallyOff, now)...)
		}
	}
	return append(out, judgeRuns(r, set, byTable, now)...)
}

// isWatched also looks at the partitions: PostgreSQL lists them as tables of their own.
func isWatched(table string, objects []adapters.StatisticsObject, watched map[string]bool) bool {
	return watched[table] || slices.ContainsFunc(objects, func(o adapters.StatisticsObject) bool {
		return o.Kind == adapters.StatsPartition && watched[o.Name]
	})
}

// size is the number of rows as far as it is known: a table without statistics has at least the rows
// that were changed in it.
func size(objects []adapters.StatisticsObject) int64 {
	var n, parts int64
	for _, o := range objects {
		var rows int64
		if o.NumRows != nil {
			rows = *o.NumRows
		} else if o.Changes != nil {
			rows = *o.Changes
		}
		switch o.Kind {
		case adapters.StatsTable:
			n = max(n, rows)
		case adapters.StatsPartition:
			parts += rows
		}
	}
	return max(n, parts)
}

func judgeTable(table string, objects []adapters.StatisticsObject, set Settings, globallyOff bool, now time.Time) []finding {
	var out []finding
	// add looks for the parts with a problem. about says what is wrong with the table itself, lead
	// comes before the names of its parts.
	add := func(kind string, test func(adapters.StatisticsObject) bool, about func(adapters.StatisticsObject) string, lead, expected string, wait time.Duration) {
		var hits []adapters.StatisticsObject
		for _, o := range objects {
			if test(o) {
				hits = append(hits, o)
			}
		}
		if len(hits) == 0 {
			return
		}
		say := func(some []adapters.StatisticsObject) string {
			self, parts := "", []adapters.StatisticsObject{}
			for _, o := range some {
				if o.Kind == adapters.StatsTable {
					self = about(o)
				} else {
					parts = append(parts, o)
				}
			}
			return sentence(self, lead, parts)
		}
		out = append(out, finding{Key: kind + "|" + table, Kind: kind, Subject: table, Table: table, Seen: say(hits), Expected: expected, Wait: wait, Parts: hits, say: say})
	}
	grace := time.Duration(set.GraceHours) * time.Hour

	if set.Missing {
		add(KindMissing, func(o adapters.StatisticsObject) bool { return o.Missing },
			func(adapters.StatisticsObject) string { return "The table has no statistics." },
			"No statistics for ", "Statistics for the table and all its parts.", grace)
	}
	if set.Stale {
		add(KindStale, func(o adapters.StatisticsObject) bool { return o.Stale },
			func(o adapters.StatisticsObject) string {
				return "Too many rows changed since the statistics were gathered" + changesText(o) + "."
			}, "Stale: ", "Statistics that were gathered after the changes.", grace)
	}
	if set.MaxAgeDays > 0 {
		limit := now.Add(-time.Duration(set.MaxAgeDays) * 24 * time.Hour)
		add(KindOld, func(o adapters.StatisticsObject) bool {
			return o.LastAnalyzed != nil && o.LastAnalyzed.Before(limit) && !o.Unchanged
		}, func(o adapters.StatisticsObject) string {
			return fmt.Sprintf("The statistics are %d days old%s.", int(now.Sub(*o.LastAnalyzed).Hours()/24), changesText(o))
		}, "Too old: ", fmt.Sprintf("Not older than %d days when rows have changed.", set.MaxAgeDays), 0)
	}
	if set.Locked {
		add(KindLocked, func(o adapters.StatisticsObject) bool { return o.Locked != "" },
			func(o adapters.StatisticsObject) string {
				return "The statistics are locked (" + o.Locked + "): nothing renews them."
			}, "Locked: ", "Statistics that are not locked.", 0)
		if !globallyOff {
			add(KindAutoOff, func(o adapters.StatisticsObject) bool { return o.AutoOff },
				func(adapters.StatisticsObject) string {
					return "The database does not renew the statistics of this table by itself: that is switched off for it."
				}, "Not renewed automatically: ", "Automatic renewal is on.", 0)
		}
	}
	return out
}

func changesText(o adapters.StatisticsObject) string {
	var parts []string
	if o.Changes != nil {
		s := thousands(*o.Changes) + " changed rows"
		if o.NumRows != nil {
			s += " of " + thousands(*o.NumRows)
		}
		parts = append(parts, s)
	}
	if o.LastAnalyzed != nil {
		parts = append(parts, "last gathered "+o.LastAnalyzed.UTC().Format(dateFormat))
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

// sentence adds "2 partitions (P1, P2), 1 index (I1)" to what is said about the table itself.
func sentence(about, lead string, parts []adapters.StatisticsObject) string {
	names := map[string][]string{}
	for _, p := range parts {
		names[p.Kind] = append(names[p.Kind], p.Name)
	}
	var groups []string
	for _, k := range []struct{ kind, one, many string }{
		{adapters.StatsPartition, "partition", "partitions"}, {adapters.StatsSubpartition, "subpartition", "subpartitions"},
		{adapters.StatsIndex, "index", "indexes"}, {adapters.StatsColumns, "column statistics", "column statistics"},
	} {
		list := names[k.kind]
		if len(list) == 0 {
			continue
		}
		word, shown := k.many, list
		if len(list) == 1 {
			word = k.one
		}
		more := ""
		if len(list) > namesShown {
			shown, more = list[:namesShown], ", …"
		}
		groups = append(groups, fmt.Sprintf("%d %s (%s%s)", len(list), word, strings.Join(shown, ", "), more))
	}
	if len(groups) == 0 {
		return about
	}
	return strings.TrimSpace(about + " " + lead + strings.Join(groups, ", ") + ".")
}

func judgeRuns(r *adapters.StatisticsReport, set Settings, byTable map[string][]adapters.StatisticsObject, now time.Time) []finding {
	var out []finding
	groups := map[string][]adapters.StatisticsRun{}
	var order []string
	for _, run := range r.Runs {
		k := run.Source + "|" + run.Name + "|" + run.Target
		if _, seen := groups[k]; !seen {
			order = append(order, k)
		}
		groups[k] = append(groups[k], run)
	}
	sort.Strings(order)
	for _, k := range order {
		runs := groups[k]
		sort.SliceStable(runs, func(i, j int) bool { return runs[i].Start.After(runs[j].Start) })
		last := runs[0]
		subject, table := runSubject(last), tableOf(last.Target, byTable)
		if set.Failed && isFailure(last) && now.Sub(last.Start) <= failedWindow && !madeGood(last, table, r.Runs, byTable) && !toldByJob(last, r.Runs) {
			out = append(out, finding{Key: KindFailed + "|" + k + "|" + last.ID, Kind: KindFailed, Subject: subject, Table: table,
				Seen: failureText(last), Expected: "The run ends without an error."})
		}
		if !set.Slow || last.Source == adapters.RunFromTask || last.Status != adapters.RunCompleted && last.Status != adapters.RunRunning {
			continue
		}
		var history []float64
		for _, run := range runs[1:] {
			if run.Status == adapters.RunCompleted {
				history = append(history, run.Seconds)
			}
		}
		if len(history) < minRuns {
			continue
		}
		if usual, limit := anomaly.Usual(history, slowFloor.Seconds()); last.Seconds > limit {
			seen := fmt.Sprintf("The run that started %s took %s.", last.Start.UTC().Format(dateFormat), duration(last.Seconds))
			if last.Status == adapters.RunRunning {
				seen = fmt.Sprintf("The run that started %s has been going on for %s.", last.Start.UTC().Format(dateFormat), duration(last.Seconds))
			}
			out = append(out, finding{Key: KindSlow + "|" + k + "|" + last.ID, Kind: KindSlow, Subject: subject, Table: table, Seen: seen,
				Expected: fmt.Sprintf("About %s, as in the %d runs before; at most %s.", duration(usual), len(history), duration(limit))})
		}
	}

	if set.NoRunHours > 0 && r.RunsKnown {
		var last *adapters.StatisticsRun
		for i, run := range r.Runs {
			if run.Status == adapters.RunCompleted && byItself(run) && (last == nil || run.Start.After(last.Start)) {
				last = &r.Runs[i]
			}
		}
		if last == nil || now.Sub(last.Start) > time.Duration(set.NoRunHours)*time.Hour {
			seen := fmt.Sprintf("No automatic or scheduled run succeeded in the last %d days.", int(runsWindow.Hours()/24))
			if last != nil {
				seen = fmt.Sprintf("The last automatic or scheduled run that succeeded started %s (%s).", last.Start.UTC().Format(dateFormat), runSubject(*last))
			}
			out = append(out, finding{Key: KindNoRun, Kind: KindNoRun, Seen: seen, Expected: fmt.Sprintf("One at least every %d hours.", set.NoRunHours)})
		}
	}
	return out
}

func isFailure(r adapters.StatisticsRun) bool {
	return r.Status == adapters.RunFailed || r.Status == adapters.RunTimedOut || r.Status == adapters.RunStopped
}

// byItself: a job started the run, not a person.
func byItself(r adapters.StatisticsRun) bool {
	return r.Source == adapters.RunFromAuto || r.Source == adapters.RunFromJob || r.Job != "" || strings.Contains(r.Name, "auto")
}

func runSubject(r adapters.StatisticsRun) string {
	if r.Target == "" {
		return r.Name
	}
	if r.Source == adapters.RunFromTask {
		return r.Target
	}
	return r.Name + " " + r.Target
}

// tableOf finds the table that a run is about: OWNER.TABLE, or that and a partition.
func tableOf(target string, byTable map[string][]adapters.StatisticsObject) string {
	for name := target; name != ""; {
		if _, ok := byTable[name]; ok {
			return name
		}
		i := strings.LastIndex(name, ".")
		if i < 0 {
			break
		}
		name = name[:i]
	}
	return ""
}

// madeGood says that the statistics were gathered after all: the table has newer ones, or a later
// run over the same schema or database had no trouble with this table.
func madeGood(failed adapters.StatisticsRun, table string, runs []adapters.StatisticsRun, byTable map[string][]adapters.StatisticsObject) bool {
	end := failed.Start
	if failed.End != nil {
		end = *failed.End
	}
	for _, o := range byTable[table] {
		same := o.Kind == adapters.StatsTable && failed.Target == table || o.Name != "" && failed.Target == table+"."+o.Name
		if table != "" && same && o.LastAnalyzed != nil && o.LastAnalyzed.After(end) {
			return true
		}
	}
	if failed.Source != adapters.RunFromTask || strings.Contains(failed.Name, "table") {
		return false
	}
	return slices.ContainsFunc(runs, func(r adapters.StatisticsRun) bool {
		return r.Source == adapters.RunFromGather && r.Name == failed.Name && r.Status == adapters.RunCompleted && r.Start.After(end)
	})
}

// toldByJob: the scheduler reports the failure of the same call already, with the same error.
func toldByJob(r adapters.StatisticsRun, runs []adapters.StatisticsRun) bool {
	return r.Source == adapters.RunFromGather && r.Job != "" && slices.ContainsFunc(runs, func(j adapters.StatisticsRun) bool {
		same := j.Source == adapters.RunFromJob && strings.HasSuffix(j.Name, "."+r.Job) || j.Source == adapters.RunFromAuto && j.Job == r.Job
		return same && isFailure(j) &&
			!r.Start.Before(j.Start.Add(-time.Minute)) && j.End != nil && !r.Start.After(j.End.Add(time.Minute))
	})
}

func failureText(r adapters.StatisticsRun) string {
	how := map[string]string{adapters.RunFailed: "failed", adapters.RunTimedOut: "ran out of time", adapters.RunStopped: "was stopped before it was done"}[r.Status]
	s := fmt.Sprintf("The run that started %s %s after %s", r.Start.UTC().Format(dateFormat), how, duration(r.Seconds))
	if r.Error == "" {
		return s + "."
	}
	return s + ": " + shorten(r.Error, 500)
}

func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func duration(seconds float64) string {
	d := time.Duration(seconds) * time.Second
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min %d s", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
}

func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
