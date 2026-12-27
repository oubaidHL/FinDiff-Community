// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestDumpLogSequenceIsPerJobAndGapFree(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); s.AppendDumpLog(ctx, "a", "info", "x") }()
	}
	wg.Wait()
	s.AppendDumpLog(ctx, "b", "info", "first of b")
	la, _ := s.ListDumpLogs(ctx, "a", 0, 100)
	if len(la) != 20 {
		t.Fatalf("got %d logs", len(la))
	}
	for i, l := range la {
		if l.Seq != i+1 {
			t.Fatalf("sequence gap at %d: %d", i, l.Seq)
		}
	}
	if lb, _ := s.ListDumpLogs(ctx, "b", 0, 10); len(lb) != 1 || lb[0].Seq != 1 {
		t.Fatalf("job b: %+v", lb)
	}
	if tail, _ := s.ListDumpLogs(ctx, "a", 15, 100); len(tail) != 5 || tail[0].Seq != 16 {
		t.Fatalf("after=15: %+v", tail)
	}
}

func TestConsumeShareDownloadNeverExceedsLimit(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	id, _ := s.CreateDumpShare(ctx, DumpShare{JobID: "j", TokenHash: "h", ExpiresAt: time.Now().Add(time.Hour), MaxDownloads: 3})

	var ok int32
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got, err := s.ConsumeDumpShareDownload(ctx, id, time.Now()); err == nil && got {
				atomic.AddInt32(&ok, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 3 {
		t.Fatalf("%d downloads were granted for a limit of 3", ok)
	}
}

func TestConsumeShareRespectsExpiryAndRevocation(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	id, _ := s.CreateDumpShare(ctx, DumpShare{JobID: "j", TokenHash: "h1", ExpiresAt: time.Now().Add(time.Hour), MaxDownloads: 5})
	if ok, _ := s.ConsumeDumpShareDownload(ctx, id, time.Now().Add(2*time.Hour)); ok {
		t.Fatal("expired share was usable")
	}
	if ok, _ := s.ConsumeDumpShareDownload(ctx, id, time.Now()); !ok {
		t.Fatal("valid share refused")
	}
	s.RevokeDumpShare(ctx, id)
	if ok, _ := s.ConsumeDumpShareDownload(ctx, id, time.Now()); ok {
		t.Fatal("revoked share was usable")
	}
}

func TestFinishDumpJobDoesNotOverwriteTerminalState(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	id, _ := s.CreateDumpJob(ctx, DumpJob{Kind: DumpKindExport})
	s.FinishDumpJob(ctx, id, DumpCancelled, "cancelled", "", 0)
	s.FinishDumpJob(ctx, id, DumpFailed, "late error from the cancelled goroutine", "", 0)
	j, _ := s.GetDumpJob(ctx, id)
	if j.Status != DumpCancelled {
		t.Fatalf("status was overwritten: %s", j.Status)
	}
}

func TestDeleteDatabaseRemovesSchedulesButKeepsHistory(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	db, _ := s.CreateMonitoredDatabase(ctx, MonitoredDatabase{Name: "d", EngineType: "sqlite", ConnectionStringEncrypted: "x"})
	sch, _ := s.CreateDumpSchedule(ctx, DumpSchedule{Name: "s", Kind: DumpKindExport, DatabaseID: db, IntervalMinutes: 60, Enabled: true})
	job, _ := s.CreateDumpJob(ctx, DumpJob{Kind: DumpKindExport, DatabaseID: db, DatabaseName: "d"})
	if err := s.DeleteMonitoredDatabase(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetDumpSchedule(ctx, sch); got != nil {
		t.Fatal("schedule for a deleted database survived")
	}
	if j, _ := s.GetDumpJob(ctx, job); j == nil || j.DatabaseName != "d" {
		t.Fatal("dump history should survive, carrying the database name")
	}
}
