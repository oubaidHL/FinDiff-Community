// SPDX-License-Identifier: AGPL-3.0-only

package statswatch

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
)

var now = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) *time.Time { t := now.Add(-d); return &t }
func num(n int64) *int64             { return &n }

const day = 24 * time.Hour

func judge(engine string, r adapters.StatisticsReport, watched ...string) map[string]finding {
	w := map[string]bool{}
	for _, t := range watched {
		w[t] = true
	}
	out := map[string]finding{}
	for _, f := range evaluate(engine, &r, DefaultSettings(engine), w, now) {
		out[f.Kind+" "+f.Subject] = f
	}
	return out
}

func kinds(found map[string]finding) []string {
	out := []string{}
	for k := range found {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func table(name string, change func(*adapters.StatisticsObject)) adapters.StatisticsObject {
	o := adapters.StatisticsObject{Table: name, Kind: adapters.StatsTable, LastAnalyzed: ago(time.Hour), NumRows: num(100), Changes: num(0), Unchanged: true}
	change(&o)
	return o
}

func TestTableRules(t *testing.T) {
	stale := func(o *adapters.StatisticsObject) { o.Stale, o.Unchanged, o.Changes = true, false, num(1500) }
	cases := []struct {
		name    string
		objects []adapters.StatisticsObject
		want    []string
	}{
		{"nothing wrong", []adapters.StatisticsObject{table("A.T", func(*adapters.StatisticsObject) {})}, nil},
		{"stale", []adapters.StatisticsObject{table("A.T", stale)}, []string{"STATS_STALE A.T"}},
		{"a small table that nobody watches", []adapters.StatisticsObject{table("A.OTHER", stale)}, nil},
		{"a large table that nobody watches", []adapters.StatisticsObject{table("A.OTHER", func(o *adapters.StatisticsObject) { stale(o); o.NumRows = num(1_000_000) })}, []string{"STATS_STALE A.OTHER"}},
		{"large by its changes only", []adapters.StatisticsObject{table("A.OTHER", func(o *adapters.StatisticsObject) {
			o.Missing, o.LastAnalyzed, o.NumRows, o.Changes = true, nil, nil, num(5_000_000)
		})}, []string{"STATS_MISSING A.OTHER"}},
		{"locked", []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) { o.Locked = "ALL" })}, []string{"STATS_LOCKED A.T"}},
		{"switched off", []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) { o.AutoOff = true })}, []string{"STATS_AUTO_OFF A.T"}},
		{"old but nothing changed", []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) { o.LastAnalyzed = ago(400 * day) })}, nil},
		{"old and changed", []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) {
			o.LastAnalyzed, o.Changes, o.Unchanged = ago(31*day), num(3), false
		})}, []string{"STATS_OLD A.T"}},
		{"old with an index, but nothing changed", []adapters.StatisticsObject{
			table("A.T", func(o *adapters.StatisticsObject) { o.LastAnalyzed = ago(40 * day) }),
			table("A.T", func(o *adapters.StatisticsObject) {
				o.Kind, o.Name, o.LastAnalyzed, o.Changes = adapters.StatsIndex, "PK", ago(40*day), nil
			}),
		}, nil},
		{"one partition", []adapters.StatisticsObject{
			table("A.T", func(*adapters.StatisticsObject) {}),
			table("A.T", func(o *adapters.StatisticsObject) { o.Kind, o.Name, o.Missing = adapters.StatsPartition, "P1", true }),
		}, []string{"STATS_MISSING A.T"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := kinds(judge("oracle", adapters.StatisticsReport{Objects: c.objects}, "A.T"))
			if !slices.Equal(got, append([]string{}, c.want...)) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestTheTextSaysWhatWasSeen(t *testing.T) {
	objects := []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) {
		o.Stale, o.Changes, o.NumRows, o.Unchanged = true, num(1500000), num(2000000), false
	})}
	for i := range 7 {
		objects = append(objects, table("A.T", func(o *adapters.StatisticsObject) {
			o.Kind, o.Name, o.Stale = adapters.StatsPartition, fmt.Sprintf("P%d", i+1), true
		}))
	}
	f := judge("oracle", adapters.StatisticsReport{Objects: objects})["STATS_STALE A.T"]
	want := "Too many rows changed since the statistics were gathered (1,500,000 changed rows of 2,000,000, last gathered 2026-12-30 11:00 UTC). Stale: 7 partitions (P1, P2, P3, P4, P5, …)."
	if f.Seen != want || f.Wait != 48*time.Hour {
		t.Errorf("%q, wait %v", f.Seen, f.Wait)
	}
}

func run(source, name, target, status string, start time.Duration, seconds float64) adapters.StatisticsRun {
	r := adapters.StatisticsRun{ID: fmt.Sprint(source, start), Source: source, Name: name, Target: target, Status: status, Start: *ago(start), Seconds: seconds}
	if status != adapters.RunRunning {
		end := r.Start.Add(time.Duration(seconds) * time.Second)
		r.End = &end
	}
	return r
}

func TestFailedRuns(t *testing.T) {
	good := run("auto", "auto job", "", adapters.RunCompleted, time.Hour, 60)
	broken := run("gather", "gather_table_stats", "A.T", adapters.RunFailed, 10*time.Hour, 60)
	broken.Error = "ORA-01555: snapshot too old"
	const failed = "STATS_GATHER_FAILED gather_table_stats A.T"
	cases := []struct {
		name    string
		runs    []adapters.StatisticsRun
		objects []adapters.StatisticsObject
		want    []string
	}{
		{"failed", []adapters.StatisticsRun{good, broken}, nil, []string{failed}},
		{"the next run was fine", []adapters.StatisticsRun{good, broken, run("gather", "gather_table_stats", "A.T", adapters.RunCompleted, 2*time.Hour, 60)}, nil, nil},
		{"the table has newer statistics", []adapters.StatisticsRun{good, broken}, []adapters.StatisticsObject{table("A.T", func(*adapters.StatisticsObject) {})}, nil},
		{"the table has older statistics", []adapters.StatisticsRun{good, broken}, []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) { o.LastAnalyzed = ago(3 * day) })}, []string{failed}},
		{"long ago", []adapters.StatisticsRun{good, run("gather", "gather_table_stats", "A.T", adapters.RunFailed, 8*day, 60)}, nil, nil},
		{"out of time", []adapters.StatisticsRun{good, run("task", "gather_schema_stats", "A.T", adapters.RunTimedOut, 5*time.Hour, 60)}, nil, []string{"STATS_GATHER_FAILED A.T"}},
		{"a later run over the schema was fine", []adapters.StatisticsRun{good, run("task", "gather_schema_stats", "A.T", adapters.RunTimedOut, 5*time.Hour, 60),
			run("gather", "gather_schema_stats", "A", adapters.RunCompleted, 2*time.Hour, 60)}, nil, nil},
		{"the automatic job was stopped", []adapters.StatisticsRun{run("auto", "auto job", "", adapters.RunStopped, 2*time.Hour, 60), run("scheduler", "A.J", "", adapters.RunCompleted, time.Hour, 60)}, nil, []string{"STATS_GATHER_FAILED auto job"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := kinds(judge("oracle", adapters.StatisticsReport{Runs: c.runs, Objects: c.objects, RunsKnown: true}, "A.T"))
			if !slices.Equal(got, append([]string{}, c.want...)) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
	seen := judge("oracle", adapters.StatisticsReport{Runs: []adapters.StatisticsRun{broken}})[failed].Seen
	if seen != "The run that started 2026-12-30 02:00 UTC failed after 1 min 0 s: ORA-01555: snapshot too old" {
		t.Error(seen)
	}
}

func TestAFailureIsReportedOnceWhenAJobMadeTheCall(t *testing.T) {
	job := run("scheduler", "A.NIGHTLY", "", adapters.RunFailed, 5*time.Hour, 60)
	call := run("gather", "gather_table_stats", "A.T", adapters.RunFailed, 5*time.Hour-10*time.Second, 5)
	call.Job = "NIGHTLY"
	if got := kinds(judge("oracle", adapters.StatisticsReport{Runs: []adapters.StatisticsRun{job, call}})); !slices.Equal(got, []string{"STATS_GATHER_FAILED A.NIGHTLY"}) {
		t.Error(got)
	}
}

func TestAFailureOfTheAutomaticJobIsReportedOnce(t *testing.T) {
	auto := run(adapters.RunFromAuto, "auto optimizer stats collection", "", adapters.RunStopped, 5*time.Hour, 14400)
	call := run(adapters.RunFromGather, "gather_database_stats (auto)", "", adapters.RunTimedOut, 5*time.Hour, 14400)
	auto.Job, call.Job = "ORA$AT_OS_OPT_SY_1", "ORA$AT_OS_OPT_SY_1"
	n := 0
	for k := range judge("oracle", adapters.StatisticsReport{Runs: []adapters.StatisticsRun{auto, call}}) {
		if strings.HasPrefix(k, KindFailed) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the failure was reported %d times", n)
	}
}

func TestSlowRuns(t *testing.T) {
	history := func(latest adapters.StatisticsRun, n int) adapters.StatisticsReport {
		runs := []adapters.StatisticsRun{latest}
		for i := range n {
			runs = append(runs, run("scheduler", "A.J", "", adapters.RunCompleted, time.Duration(i+1)*day, float64(600+i*10)))
		}
		return adapters.StatisticsReport{Runs: runs}
	}
	const slow = "STATS_GATHER_SLOW A.J"
	f, ok := judge("oracle", history(run("scheduler", "A.J", "", adapters.RunCompleted, time.Hour, 3600), 6))[slow]
	if !ok || !strings.Contains(f.Seen, "took 1 h 0 min") || f.Expected != "About 10 min 25 s, as in the 6 runs before; at most 31 min 15 s." {
		t.Errorf("%+v", f)
	}
	if f := judge("oracle", history(run("scheduler", "A.J", "", adapters.RunRunning, time.Hour, 3600), 6))[slow]; !strings.Contains(f.Seen, "has been going on for 1 h 0 min") {
		t.Errorf("%+v", f)
	}
	if _, ok := judge("oracle", history(run("scheduler", "A.J", "", adapters.RunCompleted, time.Hour, 3600), 4))[slow]; ok {
		t.Error("judged without enough history")
	}
	if _, ok := judge("oracle", history(run("scheduler", "A.J", "", adapters.RunCompleted, time.Hour, 1200), 6))[slow]; ok {
		t.Error("twice as long is not unusual")
	}
}

func TestNoRecentRun(t *testing.T) {
	const kind = "STATS_NO_RECENT_RUN "
	byHand := run("gather", "gather_table_stats", "A.T", adapters.RunCompleted, time.Hour, 5)
	old := run("auto", "auto job", "", adapters.RunCompleted, 3*day, 5)
	f, ok := judge("oracle", adapters.StatisticsReport{Runs: []adapters.StatisticsRun{byHand, old}, RunsKnown: true})[kind]
	if !ok || f.Seen != "The last automatic or scheduled run that succeeded started 2026-12-27 12:00 UTC (auto job)." || f.Expected != "One at least every 48 hours." {
		t.Errorf("%+v", f)
	}
	if f := judge("oracle", adapters.StatisticsReport{RunsKnown: true})[kind]; !strings.Contains(f.Seen, "in the last 30 days") {
		t.Errorf("%+v", f)
	}
	if got := judge("oracle", adapters.StatisticsReport{}); len(got) > 0 { // the list of runs could not be read
		t.Errorf("%v", got)
	}
	byJob := byHand
	byJob.Job = "NIGHTLY"
	if got := judge("oracle", adapters.StatisticsReport{Runs: []adapters.StatisticsRun{byJob}, RunsKnown: true}); len(got) > 0 {
		t.Errorf("%v", got)
	}
}

func TestSwitchedOffForTheWholeDatabase(t *testing.T) {
	off := adapters.StatisticsReport{
		Settings: []adapters.StatisticsSetting{{Name: "AUTO_UPDATE_STATISTICS", Value: "OFF", Problem: true}},
		Objects:  []adapters.StatisticsObject{table("dbo.t", func(o *adapters.StatisticsObject) { o.AutoOff = true })},
	}
	if got := kinds(judge("mssql", off, "dbo.t")); !slices.Equal(got, []string{"STATS_AUTO_OFF "}) {
		t.Error("one finding for the database, not one for each table:", got)
	}
	off.Objects = nil
	if got := kinds(judge("oracle", off)); len(got) > 0 {
		t.Error("Oracle's automatic job may be off on purpose:", got)
	}
}

func TestSettingsAreChecked(t *testing.T) {
	bad := []func(*Settings){
		func(s *Settings) { s.IntervalMinutes = 1 }, func(s *Settings) { s.LargeRows = 0 }, func(s *Settings) { s.MaxAgeDays = -1 },
		func(s *Settings) { s.GraceHours = -1 }, func(s *Settings) { s.NoRunHours = 24 * 40 }, func(s *Settings) { s.Jobs = []string{"*"} }, func(s *Settings) { s.Jobs = []string{"*.*"} },
	}
	for i, change := range bad {
		s := DefaultSettings("oracle")
		if change(&s); s.validate() == nil {
			t.Errorf("case %d was accepted", i)
		}
	}
	s := DefaultSettings("oracle")
	s.Jobs = []string{" DWH.STATS_* ", ""}
	if err := s.validate(); err != nil || !slices.Equal(s.Jobs, []string{"DWH.STATS_*"}) {
		t.Error(err, s.Jobs)
	}
	if got := parseSettings("oracle", `{"max_age_days":7}`); got.MaxAgeDays != 7 || !got.Enabled || got.GraceHours != 48 {
		t.Errorf("a setting that is not stored keeps its default: %+v", got)
	}
}
