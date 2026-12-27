// SPDX-License-Identifier: AGPL-3.0-only

package scheduler

import (
	"context"
	"encoding/base64"
	"net"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/diffengine"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

func TestTickFollowsTheMostFrequentTable(t *testing.T) {
	sec := func(n int) store.TableMapping { return store.TableMapping{SnapshotIntervalSeconds: &n} }
	for _, c := range []struct {
		db     int
		tables []store.TableMapping
		want   int
	}{
		{900, nil, 900},
		{900, []store.TableMapping{{}, sec(86400)}, 900},
		{900, []store.TableMapping{sec(300), sec(86400)}, 300},
		{900, []store.TableMapping{sec(5)}, 60},
		{10, nil, 60},
	} {
		if got := tickSeconds(c.db, c.tables); got != c.want {
			t.Errorf("tickSeconds(%d, %d tables) = %d, want %d", c.db, len(c.tables), got, c.want)
		}
	}
}

func TestMissedExpectedChangeIsAnnouncedOnce(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := s.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "prod", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 900})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for name, to := range map[string]time.Time{"rate reset": now.Add(-time.Hour), "still open": now.Add(time.Hour)} {
		if _, err := s.CreateExpectedChange(ctx, store.ExpectedChange{DatabaseID: db, TableName: "rates", Description: name, ExpectedFrom: now.Add(-2 * time.Hour), ExpectedTo: to}); err != nil {
			t.Fatal(err)
		}
	}
	sch := New(s, nil, telemetry.New(s), nil)
	var sent []notify.Notice
	sch.SetNoticeSender(func(_ context.Context, n notify.Notice) { sent = append(sent, n) })
	for i := 0; i < 2; i++ {
		if err := sch.expireExpectedChanges(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 1 || sent[0].DatabaseID != db || sent[0].Table != "rates" {
		t.Fatalf("sent %+v", sent)
	}
}

// The change may well have happened inside its window: nobody knows before the next good scan.
func TestAnExpectedChangeWaitsForTheScanAfterItsWindow(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, _ := s.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "prod", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 86400, IsActive: true})
	for _, table := range []string{"rates", "fees"} {
		if _, err := s.UpsertTableMapping(ctx, store.TableMapping{DatabaseID: db, RawTableName: table, IsMonitored: true}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	for _, table := range []string{"rates", ""} { // one for a table, one for the whole database
		if _, err := s.CreateExpectedChange(ctx, store.ExpectedChange{DatabaseID: db, TableName: table, Description: "x", ExpectedFrom: now.Add(-3 * time.Hour), ExpectedTo: now.Add(-2 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	sch := New(s, nil, telemetry.New(s), nil)
	sent := 0
	sch.SetNoticeSender(func(context.Context, notify.Notice) { sent++ })
	scanned := func(table string, at time.Time, failure string, want int) {
		t.Helper()
		if err := s.InsertScanRun(ctx, store.ScanRun{DatabaseID: db, TableName: table, StartedAt: at, FinishedAt: at.Add(time.Second), ErrorMessage: failure}); err != nil {
			t.Fatal(err)
		}
		if err := sch.expireExpectedChanges(ctx); err != nil {
			t.Fatal(err)
		}
		if sent != want {
			t.Fatalf("after the scan of %s: %d alerts, want %d", table, sent, want)
		}
	}
	scanned("rates", now.Add(-4*time.Hour), "", 0)      // before the window
	scanned("rates", now.Add(-time.Hour), "refused", 0) // failed: it has seen nothing
	scanned("rates", now.Add(-time.Minute), "", 1)      // the one about this table
	scanned("fees", now.Add(-time.Minute), "", 2)       // now every table has been looked at
}

func TestTheIntervalCountsFromTheLastScanNotFromTheRestart(t *testing.T) {
	now := time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC)
	day := 86400
	for name, c := range map[string]struct {
		last time.Time
		want time.Time
	}{
		"scanned 20 h ago":   {now.Add(-20 * time.Hour), now.Add(4 * time.Hour)},
		"overdue":            {now.Add(-30 * time.Hour), now.Add(startDelay)},
		"clock was set back": {now.Add(48 * time.Hour), now.Add(24 * time.Hour)},
	} {
		s := newInterval(c.last, day, now)
		if got := s.Next(now); !got.Equal(c.want) {
			t.Errorf("%s: first run at %v, want %v", name, got, c.want)
		}
		if got := s.Next(c.want); !got.Equal(c.want.Add(24 * time.Hour)) {
			t.Errorf("%s: second run at %v", name, got)
		}
	}
}

func TestReloadKeepsTheRhythm(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec := telemetry.New(st)
	id, _ := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "d", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 86400, IsActive: true})
	started := time.Now().UTC().Add(-23 * time.Hour)
	if err := st.InsertScanRun(ctx, store.ScanRun{DatabaseID: id, TableName: "t", StartedAt: started, FinishedAt: started}); err != nil {
		t.Fatal(err)
	}
	sch := New(st, diffengine.NewService(st, nil, rec, nil, nil), rec, nil)
	for i := 0; i < 2; i++ {
		if err := sch.Reload(ctx); err != nil {
			t.Fatal(err)
		}
	}
	defer sch.cron.Stop()
	time.Sleep(20 * time.Millisecond) // the cron loop fills in Next
	next := sch.cron.Entries()[0].Next
	for _, e := range sch.cron.Entries() {
		if _, ok := e.Schedule.(interval); ok {
			next = e.Next
		}
	}
	if d := time.Until(next); d < 55*time.Minute || d > 65*time.Minute {
		t.Fatalf("the next scan is in %v, want about 1 h", d)
	}
}

func TestAPlannedScanDoesNotQueueBehindARunningOne(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	silent, err := net.Listen("tcp", "127.0.0.1:0") // a server that takes the call and says nothing
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	calls := make(chan net.Conn, 10)
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			calls <- c
		}
	}()
	box, _ := crypto.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	enc, _ := box.Encrypt("postgres://u:p@" + silent.Addr().String() + "/d?sslmode=disable")
	id, err := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "d", EngineType: "postgres", ConnectionStringEncrypted: enc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertTableMapping(ctx, store.TableMapping{DatabaseID: id, RawTableName: "public.t", IsMonitored: true}); err != nil {
		t.Fatal(err)
	}
	rec := telemetry.New(st)
	sch := New(st, diffengine.NewService(st, box, rec, nil, nil), rec, nil)

	first := make(chan struct{})
	go func() { sch.runSnapshot(id); close(first) }()
	var call net.Conn
	select {
	case call = <-calls:
	case <-time.After(20 * time.Second):
		t.Fatal("the scan does not call the server")
	}
	second := make(chan struct{})
	go func() { sch.runSnapshot(id); close(second) }()
	select {
	case <-second:
	case <-time.After(5 * time.Second):
		t.Error("the second scan waits for the first")
	}
	select {
	case <-first:
		t.Error("the first scan should still be running")
	default:
	}
	call.Close()
	silent.Close()
	for _, c := range []chan struct{}{first, second} {
		select {
		case <-c:
		case <-time.After(20 * time.Second):
			t.Fatal("a scan does not end")
		}
	}
}

// Large tables take long to read, and one that is cut off never gets its deleted rows reported.
func TestTheTimeLimitLeavesRoomForLargeTables(t *testing.T) {
	if diffengine.ScanTimeout < time.Hour {
		t.Fatalf("a scan may take only %v", diffengine.ScanTimeout)
	}
}
