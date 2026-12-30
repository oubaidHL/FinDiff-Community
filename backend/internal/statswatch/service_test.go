// SPDX-License-Identifier: AGPL-3.0-only

package statswatch

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

type fakeDB struct {
	adapters.DBAdapter
	report adapters.StatisticsReport
	err    error
	asked  adapters.StatisticsRequest
}

func (f *fakeDB) Close() error { return nil }
func (f *fakeDB) ReadStatistics(_ context.Context, want adapters.StatisticsRequest) (*adapters.StatisticsReport, error) {
	f.asked = want
	r := f.report
	return &r, f.err
}

type world struct {
	t    *testing.T
	svc  *Service
	db   *fakeDB
	id   string
	sent [][]notify.EventContext
	at   time.Time
}

func newWorld(t *testing.T) *world {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := crypto.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := box.Encrypt("oracle://invented")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id, err := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "dwh", EngineType: "oracle", ConnectionStringEncrypted: conn, IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertTableMapping(ctx, store.TableMapping{DatabaseID: id, RawTableName: "A.T", BusinessLabel: "Sales", IsMonitored: true}); err != nil {
		t.Fatal(err)
	}
	rec := telemetry.New(st)
	w := &world{t: t, svc: New(st, box, rec, notify.NewDispatcher(st, box, rec)), db: &fakeDB{}, id: id, at: now}
	w.svc.now = func() time.Time { return w.at }
	w.svc.open = func(context.Context, string, string) (adapters.DBAdapter, error) { return w.db, nil }
	w.svc.send = func(_ context.Context, e []notify.EventContext, _ *string) { w.sent = append(w.sent, e) }
	return w
}

// check runs one check after some time and returns the kinds that were announced by it.
func (w *world) check(later time.Duration) []string {
	w.t.Helper()
	w.at, w.sent = w.at.Add(later), nil
	if err := w.svc.Check(context.Background(), w.id); err != nil {
		w.t.Fatal(err)
	}
	out := []string{}
	for _, batch := range w.sent {
		for _, e := range batch {
			out = append(out, e.Payload.ChangeType)
		}
	}
	return out
}

func (w *world) want(got []string, want ...string) {
	w.t.Helper()
	if !slices.Equal(got, append([]string{}, want...)) {
		w.t.Fatalf("announced %v, want %v", got, want)
	}
}

func TestStaleStatisticsAreAnnouncedOnceAndAfterTheWait(t *testing.T) {
	w := newWorld(t)
	w.db.report.Objects = []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) { o.Stale, o.Changes, o.Unchanged = true, num(50), false })}
	w.want(w.check(0))
	w.want(w.check(47 * time.Hour))
	w.want(w.check(time.Hour), KindStale)
	if !slices.Equal(w.db.asked.Watched, []string{"A.T"}) {
		t.Errorf("asked for %+v", w.db.asked)
	}
	p := w.sent[0][0].Payload
	if p.TableLabel != "Sales" || p.TableRaw != "A.T" || p.Environment != "dwh" || !strings.Contains(p.Changes[0].NewValue, "since 2026-12-30 12:00 UTC at least") {
		t.Errorf("%+v", p)
	}
	w.want(w.check(24 * time.Hour))

	w.db.report.Objects[0].Stale = false
	w.want(w.check(time.Hour))
	if v, err := w.svc.Get(context.Background(), w.id); err != nil || len(v.Findings) != 0 || !v.Report.Tables[0].Watched {
		t.Fatalf("%+v %v", v, err)
	}
	w.db.report.Objects[0].Stale = true
	w.want(w.check(time.Hour)) // the wait starts again
}

func TestEveryFailedRunIsAnnounced(t *testing.T) {
	w := newWorld(t)
	w.db.report.Runs = []adapters.StatisticsRun{run("scheduler", "A.J", "", adapters.RunFailed, time.Hour, 5)}
	w.want(w.check(0), KindFailed)
	w.want(w.check(time.Hour))
	w.db.report.Runs = append(w.db.report.Runs, run("scheduler", "A.J", "", adapters.RunFailed, -23*time.Hour, 5))
	w.want(w.check(23*time.Hour), KindFailed)
}

func TestSnooze(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.db.report.Objects = []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) { o.Locked = "ALL" })}
	if _, err := w.svc.Silence(ctx, w.id, KindLocked, "A.T", "", 24, "somebody"); err != nil {
		t.Fatal(err)
	}
	w.want(w.check(0))
	w.want(w.check(25*time.Hour), KindLocked) // still like this when the snooze is over

	for _, bad := range []struct {
		kind  string
		hours int
	}{{"NONSENSE", 5}, {"", 0}, {"", 9000}} {
		if _, err := w.svc.Silence(ctx, w.id, bad.kind, "", "", bad.hours, ""); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	if !silenced(store.StatsFinding{Kind: KindOld, Subject: "A.T"}, []store.StatsSilence{{Subject: "A.T"}}) || silenced(store.StatsFinding{Kind: KindOld, Subject: "A.X"}, []store.StatsSilence{{Subject: "A.T"}}) {
		t.Error("a snooze without a kind covers all kinds of its table and no other table")
	}
}

func TestAFailedReadingKeepsWhatIsKnown(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.db.report.Objects = []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) { o.Locked = "ALL" })}
	w.want(w.check(0), KindLocked)

	w.db.err = errors.New("no route")
	if err := w.svc.Check(ctx, w.id); err == nil {
		t.Fatal("no error")
	}
	v, err := w.svc.Get(ctx, w.id)
	if err != nil || v.LastError != "no route" || len(v.Findings) != 1 || v.Report == nil {
		t.Fatalf("%+v %v", v, err)
	}

	// One part could not be read: its problems are not gone, and are not announced again later.
	w.db.err = nil
	locked := w.db.report
	w.db.report = adapters.StatisticsReport{Gaps: []adapters.StatisticsGap{{Part: "partitions", Error: "ORA-00600"}}}
	w.want(w.check(time.Hour))
	w.db.report = locked
	w.want(w.check(time.Hour))
}

func part(name string, stale bool, analyzed time.Time) adapters.StatisticsObject {
	return table("A.T", func(o *adapters.StatisticsObject) {
		o.Kind, o.Name, o.Stale, o.LastAnalyzed = adapters.StatsPartition, name, stale, &analyzed
	})
}

func (w *world) seen() string {
	w.t.Helper()
	if len(w.sent) != 1 || len(w.sent[0]) != 1 {
		w.t.Fatalf("sent %+v", w.sent)
	}
	return w.sent[0][0].Payload.Changes[0].NewValue
}

func TestEveryPartitionHasItsOwnWait(t *testing.T) {
	w := newWorld(t)
	old := now.Add(-100 * time.Hour)
	set := func(stale ...string) {
		w.db.report.Objects = []adapters.StatisticsObject{table("A.T", func(*adapters.StatisticsObject) {})}
		for _, p := range []string{"P1", "P2", "P3", "P7"} {
			w.db.report.Objects = append(w.db.report.Objects, part(p, slices.Contains(stale, p), old))
		}
	}
	// A new partition is stale every day, and repaired in the night after.
	set("P1")
	w.want(w.check(0))
	set("P2")
	w.want(w.check(24 * time.Hour))
	set("P3")
	w.want(w.check(24 * time.Hour))

	// P3 stays: its own 48 hours count.
	w.want(w.check(47 * time.Hour))
	set("P3", "P7")
	w.want(w.check(time.Hour), KindStale)
	if got := w.seen(); got != "Stale: 1 partition (P3). It has been like this since 2027-01-01 12:00 UTC at least." {
		t.Error(got)
	}
	// P7 is a new problem, although the table has been announced.
	w.want(w.check(48*time.Hour), KindStale)
	if got := w.seen(); got != "Stale: 1 partition (P7). It has been like this since 2027-01-03 12:00 UTC at least." {
		t.Error(got)
	}
	w.want(w.check(48 * time.Hour))
	if v, err := w.svc.Get(context.Background(), w.id); err != nil || len(v.Findings) != 1 || v.Findings[0].Seen != "Stale: 2 partitions (P3, P7)." || v.Findings[0].AlertedAt == nil {
		t.Errorf("%+v %v", v, err)
	}
}

func TestABusyTableThatIsGatheredEveryNightIsNoProblem(t *testing.T) {
	w := newWorld(t)
	for range 5 {
		gathered := w.at.Add(-2 * time.Hour)
		w.db.report.Objects = []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) { o.Stale, o.LastAnalyzed = true, &gathered })}
		w.want(w.check(0))
		second := gathered.Add(time.Second) // the same gathering: the times are worked out from ages
		w.db.report.Objects[0].LastAnalyzed = &second
		w.want(w.check(24 * time.Hour))
	}
	w.want(w.check(24*time.Hour), KindStale) // and now nobody gathered any more
}

func TestALostRightIsNoRepair(t *testing.T) {
	w := newWorld(t)
	full := adapters.StatisticsReport{Objects: []adapters.StatisticsObject{table("A.T", func(o *adapters.StatisticsObject) { o.Locked = "ALL" })},
		Runs: []adapters.StatisticsRun{run("scheduler", "A.J", "", adapters.RunFailed, time.Hour, 5)}}
	w.db.report = full
	w.want(w.check(0), KindLocked, KindFailed)

	w.db.report = adapters.StatisticsReport{Gaps: []adapters.StatisticsGap{
		{Part: "tables", Views: []string{"DBA_TAB_STATISTICS"}, Partial: true}, {Part: "jobs", Views: []string{"DBA_SCHEDULER_JOBS"}, Partial: true}}}
	limited := w.db.report.Gaps
	for range 3 {
		w.want(w.check(time.Hour))
	}
	w.db.report = full
	w.want(w.check(time.Hour)) // nothing is said twice

	// Without the right from the start, a problem that is gone is gone.
	w = newWorld(t)
	full.Gaps = limited
	w.db.report = full
	w.want(w.check(0), KindLocked, KindFailed)
	w.db.report = adapters.StatisticsReport{Gaps: limited}
	w.check(time.Hour)
	if v, err := w.svc.Get(context.Background(), w.id); err != nil || len(v.Findings) != 0 {
		t.Errorf("%+v %v", v.Findings, err)
	}
}

func TestATableThatIsCutOffTheListKeepsItsProblem(t *testing.T) {
	w := newWorld(t)
	big := table("A.BIG", func(o *adapters.StatisticsObject) { o.Locked, o.NumRows = "ALL", num(5_000_000) })
	w.db.report.Objects = []adapters.StatisticsObject{big}
	w.want(w.check(0), KindLocked)
	w.db.report = adapters.StatisticsReport{Gaps: []adapters.StatisticsGap{{Part: "truncated_tables", Partial: true}}}
	w.want(w.check(time.Hour))
	w.db.report.Objects = []adapters.StatisticsObject{big}
	w.want(w.check(time.Hour))
}

func TestASnoozeOfADatabaseProblemHidesNoTable(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	key := KindAutoOff + "|innodb_stats_auto_recalc"
	if _, err := w.svc.Silence(ctx, w.id, "", "", key, 24, "somebody"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.Silence(ctx, w.id, "", "", "NONSENSE|x", 24, ""); err == nil {
		t.Error("an unknown problem was accepted")
	}
	silences, err := w.svc.store.ListStatsSilences(ctx, w.id, w.at)
	if err != nil || len(silences) != 1 {
		t.Fatal(silences, err)
	}
	for k, want := range map[string]bool{key: true, KindAutoOff + "|innodb_stats_persistent": false, KindAutoOff + "|A.T": false} {
		if silenced(store.StatsFinding{Key: k, Kind: KindAutoOff}, silences) != want {
			t.Error(k)
		}
	}
}

func TestDue(t *testing.T) {
	set := DefaultSettings("oracle")
	if !due(store.StatsWatch{}, set, now) || due(store.StatsWatch{CheckedAt: ago(5 * time.Hour)}, set, now) || !due(store.StatsWatch{CheckedAt: ago(6 * time.Hour)}, set, now) {
		t.Error("the interval is not kept")
	}
	set.Enabled = false
	if due(store.StatsWatch{}, set, now) {
		t.Error("switched off")
	}
}

func TestPartsAndCounts(t *testing.T) {
	w := newWorld(t)
	part := func(kind, name string, stale bool) adapters.StatisticsObject {
		return table("A.T", func(o *adapters.StatisticsObject) { o.Kind, o.Name, o.Stale = kind, name, stale })
	}
	w.db.report.Objects = []adapters.StatisticsObject{table("A.T", func(*adapters.StatisticsObject) {}), part("partition", "P1", true), part("partition", "P2", false), part("index", "I", false)}
	w.check(0)
	v, err := w.svc.Get(context.Background(), w.id)
	if err != nil || len(v.Report.Tables) != 1 || v.Report.Tables[0].Parts != (PartCount{Total: 2, Stale: 1}) || v.Report.Tables[0].Indexes.Total != 1 {
		t.Fatalf("%+v %v", v.Report, err)
	}
	parts, err := w.svc.Parts(context.Background(), w.id, "A.T")
	if err != nil || len(parts) != 3 {
		t.Fatal(parts, err)
	}
}
