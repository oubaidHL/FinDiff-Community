// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

func (f *scanFixture) messages(eventType string) []store.AppEvent {
	f.t.Helper()
	all, err := f.st.ListRecentAppEvents(f.ctx, 1000)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []store.AppEvent
	for _, e := range all {
		if e.EventType == eventType {
			out = append(out, e)
		}
	}
	return out
}

func TestSkippedScansAreReportedOncePerRunningScan(t *testing.T) {
	f := newScanFixture(t)
	for range 2 {
		release, err := f.svc.lockScan(f.ctx, f.db, false)
		if err != nil {
			t.Fatal(err)
		}
		f.svc.readingTable(f.ctx, f.db, "loans")
		for range 3 {
			_, err := f.svc.SnapshotDatabaseIfIdle(f.ctx, f.db)
			if !errors.Is(err, ErrScanRunning) || !strings.Contains(err.Error(), "loans") {
				t.Fatalf("got %v, want ErrScanRunning with the table it reads", err)
			}
		}
		release()
	}
	if n := len(f.messages("SCAN_SKIPPED")); n != 2 {
		t.Fatalf("%d messages, want one per running scan", n)
	}
}

func TestATableThatDoesNotAnswerIsReported(t *testing.T) {
	defer func(d time.Duration) { silentAfter = d }(silentAfter)
	silentAfter = 100 * time.Millisecond
	f := newScanFixture(t)
	release, err := f.svc.lockScan(f.ctx, f.db, false)
	if err != nil {
		t.Fatal(err)
	}
	f.svc.readingTable(f.ctx, f.db, "quick")
	f.svc.readingTable(f.ctx, f.db, "locked")
	time.Sleep(300 * time.Millisecond)
	release()
	got := f.messages("TABLE_NOT_ANSWERING")
	if len(got) != 1 || !strings.Contains(got[0].Message, "locked") {
		t.Fatalf("messages: %+v", got)
	}
}

func TestAScanThatDoesNotStopIsReported(t *testing.T) {
	defer func(d time.Duration) { overdueAfter = d }(overdueAfter)
	overdueAfter = 20 * time.Millisecond
	f := newScanFixture(t)
	for _, stuck := range []bool{false, true} {
		ctx, cancel := context.WithCancel(f.ctx)
		release, err := f.svc.lockScan(ctx, f.db, false)
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		if stuck {
			time.Sleep(200 * time.Millisecond)
		}
		release()
		time.Sleep(100 * time.Millisecond)
		want := 0
		if stuck {
			want = 1
		}
		if n := len(f.messages("SCAN_STUCK")); n != want {
			t.Fatalf("stuck %v: %d messages, want %d", stuck, n, want)
		}
	}
}
