// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestScheduledExportRunsAndAppliesRetention(t *testing.T) {
	e := newEnv(t)
	srcID, path := e.sqliteDB("src", true, false)
	seed(t, path, 5, 5)
	id, err := e.st.CreateDumpSchedule(e.ctx, store.DumpSchedule{Name: "nightly", Kind: store.DumpKindExport, DatabaseID: srcID, IntervalMinutes: 60, KeepLast: 2, Enabled: true, NextRunAt: time.Now().Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}

	var firstJob string
	for run := 0; run < 4; run++ {
		now := time.Now()
		e.svc.RunDueSchedules(e.ctx, now)
		sch, _ := e.st.GetDumpSchedule(e.ctx, id)
		if sch.LastJobID == "" || sch.LastJobID == firstJob {
			t.Fatalf("run %d did not start a new job: %+v", run, sch)
		}
		if run == 0 {
			firstJob = sch.LastJobID
		}
		if !sch.NextRunAt.After(now.Add(58 * time.Minute)) {
			t.Fatalf("next run not advanced by the interval: %v", sch.NextRunAt)
		}
		e.wait(sch.LastJobID)
		// make it due again
		e.st.DB().Exec(`update dump_schedules set next_run_at = ? where id = ?`, time.Now().Add(-time.Second).UTC(), id)
		time.Sleep(15 * time.Millisecond) // distinct created_at ordering
	}
	e.svc.RunDueSchedules(e.ctx, time.Now()) // final pass: status refresh + retention
	jobs, _ := e.st.ListDumpJobs(e.ctx, "", store.DumpKindExport, id, 50)
	succeeded := 0
	for _, j := range jobs {
		if j.Status == store.DumpSucceeded {
			succeeded++
		}
	}
	e.svc.Wait()
	if succeeded > 3 { // keep 2, plus at most the run that just started
		t.Fatalf("retention kept %d finished exports", succeeded)
	}
	if first, _ := e.st.GetDumpJob(e.ctx, firstJob); first != nil {
		t.Fatal("the oldest export should have been removed by retention")
	}
}

func TestScheduledImportLoadsLatestExport(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("prod", true, false)
	seed(t, srcPath, 20, 20)
	dstID, dstPath := e.sqliteDB("staging", true, true)

	opts := `{"mode":"replace"}`
	sid, err := e.st.CreateDumpSchedule(e.ctx, store.DumpSchedule{Name: "refresh staging", Kind: store.DumpKindImport, DatabaseID: dstID, SourceDatabaseID: srcID, OptionsJSON: opts, IntervalMinutes: 60, Enabled: true, NextRunAt: time.Now().Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}

	// nothing exported yet: reported clearly, nothing written, and it retries on its normal interval
	e.svc.RunDueSchedules(e.ctx, time.Now())
	sch, _ := e.st.GetDumpSchedule(e.ctx, sid)
	if !strings.HasPrefix(sch.LastStatus, "ERROR") || !strings.Contains(sch.LastStatus, "no finished export") {
		t.Fatalf("status %q", sch.LastStatus)
	}

	e.export(srcID)
	e.st.DB().Exec(`update dump_schedules set next_run_at = ? where id = ?`, time.Now().Add(-time.Second).UTC(), sid)
	e.svc.RunDueSchedules(e.ctx, time.Now())
	sch, _ = e.st.GetDumpSchedule(e.ctx, sid)
	j := e.wait(sch.LastJobID)
	if j.Status != store.DumpSucceeded || j.ScheduleID != sid {
		t.Fatalf("import job %s %q", j.Status, j.Error)
	}
	if got, want := snapshot(t, dstPath), snapshot(t, srcPath); got["clients"] != want["clients"] || got["loans"] != want["loans"] {
		t.Fatal("staging does not match prod after the scheduled import")
	}
	e.svc.RunDueSchedules(e.ctx, time.Now()) // refresh pass records the outcome
	if sch, _ = e.st.GetDumpSchedule(e.ctx, sid); sch.LastStatus != "OK" {
		t.Fatalf("status %q", sch.LastStatus)
	}
}

func TestValidateSchedule(t *testing.T) {
	e := newEnv(t)
	a, _ := e.sqliteDB("a", true, true)
	b, _ := e.sqliteDB("b", true, false) // import not enabled
	good := store.DumpSchedule{Name: "x", Kind: store.DumpKindImport, DatabaseID: a, SourceDatabaseID: b, OptionsJSON: `{"mode":"replace"}`, IntervalMinutes: 60}
	if err := e.svc.ValidateSchedule(e.ctx, good); err != nil {
		t.Fatalf("good schedule rejected: %v", err)
	}
	cases := map[string]func(d *store.DumpSchedule){
		"interval too short":     func(d *store.DumpSchedule) { d.IntervalMinutes = 1 },
		"interval too long":      func(d *store.DumpSchedule) { d.IntervalMinutes = 31 * 24 * 60 },
		"no name":                func(d *store.DumpSchedule) { d.Name = "" },
		"unknown kind":           func(d *store.DumpSchedule) { d.Kind = "sync" },
		"import into itself":     func(d *store.DumpSchedule) { d.SourceDatabaseID = d.DatabaseID },
		"import target disabled": func(d *store.DumpSchedule) { d.DatabaseID = b; d.SourceDatabaseID = a },
		"dry run schedule":       func(d *store.DumpSchedule) { d.OptionsJSON = `{"mode":"append","dry_run":true}` },
		"no mode":                func(d *store.DumpSchedule) { d.OptionsJSON = `{}` },
		"unknown database":       func(d *store.DumpSchedule) { d.DatabaseID = "zzz" },
	}
	for name, mutate := range cases {
		d := good
		mutate(&d)
		if err := e.svc.ValidateSchedule(e.ctx, d); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNextRunKeepsItsHour(t *testing.T) {
	planned := time.Date(2026, 3, 1, 2, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		now  time.Time
		want time.Time
	}{
		{planned.Add(40 * time.Second), planned.AddDate(0, 0, 1)}, // the minute tick is always a bit late
		{planned, planned.AddDate(0, 0, 1)},
		{planned.Add(75 * time.Hour), planned.AddDate(0, 0, 4)}, // off for three days: skip, do not catch up
		{planned.Add(-time.Hour), planned},
	} {
		if got := nextRun(planned, 1440, c.now); !got.Equal(c.want) {
			t.Errorf("now %v: next %v, want %v", c.now, got, c.want)
		}
	}
}

func TestScheduleWaitsForItsRunningJob(t *testing.T) {
	e := newEnv(t)
	srcID, path := e.sqliteDB("src", true, false)
	seed(t, path, 5, 5)
	id, err := e.st.CreateDumpSchedule(e.ctx, store.DumpSchedule{Name: "often", Kind: store.DumpKindExport, DatabaseID: srcID, IntervalMinutes: 5, Enabled: true, NextRunAt: time.Now().Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	slow, err := e.st.CreateDumpJob(e.ctx, store.DumpJob{Kind: store.DumpKindExport, DatabaseID: srcID, ScheduleID: id, Status: store.DumpRunning})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.RecordDumpScheduleRun(e.ctx, id, slow, "RUNNING", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	e.svc.RunDueSchedules(e.ctx, time.Now())
	if sch, _ := e.st.GetDumpSchedule(e.ctx, id); sch.LastJobID != slow {
		t.Fatal("a second export was started while the first is still running")
	}
	if err := e.st.FinishDumpJob(e.ctx, slow, store.DumpFailed, "x", "", 0); err != nil {
		t.Fatal(err)
	}
	e.svc.RunDueSchedules(e.ctx, time.Now())
	if sch, _ := e.st.GetDumpSchedule(e.ctx, id); sch.LastJobID == slow {
		t.Fatal("the next run did not start after the slow one ended")
	}
	e.svc.Wait()
}

func TestADailyDumpKeepsItsHour(t *testing.T) {
	e := newEnv(t)
	srcID, path := e.sqliteDB("src", true, false)
	seed(t, path, 5, 5)
	planned := time.Now().Add(-40 * time.Second).UTC().Truncate(time.Second)
	id, err := e.st.CreateDumpSchedule(e.ctx, store.DumpSchedule{Name: "nightly", Kind: store.DumpKindExport, DatabaseID: srcID, IntervalMinutes: 1440, Enabled: true, NextRunAt: planned})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.RunDueSchedules(e.ctx, time.Now())
	e.svc.Wait()
	if sch, _ := e.st.GetDumpSchedule(e.ctx, id); sch.LastJobID == "" || !sch.NextRunAt.Equal(planned.AddDate(0, 0, 1)) {
		t.Fatalf("next run %v, want %v", sch.NextRunAt, planned.AddDate(0, 0, 1))
	}
}
