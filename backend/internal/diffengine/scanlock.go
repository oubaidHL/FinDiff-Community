// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/networkini/findiff/backend/internal/telemetry"
)

// ErrScanRunning means another scan of the same database has not finished yet.
var ErrScanRunning = errors.New("another scan of this database is still running")

var (
	// silentAfter is how long a table may give no answer before that is reported.
	silentAfter = 5 * time.Minute
	// overdueAfter is how long a scan may go on after its time limit before that is reported.
	overdueAfter = time.Minute
)

// scanLock lets one scan at a time work on a database, and knows what that scan is doing.
type scanLock struct {
	turn chan struct{}

	mu      sync.Mutex
	started time.Time
	table   string
	silent  *time.Timer // reports the table when it runs out
	skipped bool        // a planned scan was skipped, and that was reported
}

// describe says what the running scan is doing.
func (l *scanLock) describe() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.started.IsZero() {
		return ""
	}
	s := fmt.Sprintf("it started %s ago", time.Since(l.started).Round(time.Second))
	if l.table != "" {
		s += " and is reading table " + l.table
	}
	return s
}

// lockScan makes sure only one scan at a time works on a database: two at once would each see
// the other's rows as "not seen by me" and report them as deleted. With wait false it gives up
// at once; otherwise it waits until ctx ends.
func (svc *Service) lockScan(ctx context.Context, databaseID string, wait bool) (release func(), err error) {
	l := svc.scanLock(databaseID)
	select {
	case l.turn <- struct{}{}:
		return svc.hold(ctx, l, databaseID), nil
	default:
	}
	if wait {
		select {
		case l.turn <- struct{}{}:
			return svc.hold(ctx, l, databaseID), nil
		case <-ctx.Done():
		}
	}
	doing := l.describe()
	if doing == "" { // it has just finished
		return nil, ErrScanRunning
	}
	if !wait {
		l.mu.Lock()
		first := !l.skipped
		l.skipped = true
		l.mu.Unlock()
		if first {
			svc.telemetry.Emit(ctx, "SCAN_SKIPPED", "diffengine", telemetry.Warn, &databaseID,
				"a planned scan was skipped because the scan before it is still running: "+doing+". If this happens often, choose a longer interval.", nil)
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrScanRunning, doing)
}

func (svc *Service) scanLock(databaseID string) *scanLock {
	l, _ := svc.scanLocks.LoadOrStore(databaseID, &scanLock{turn: make(chan struct{}, 1)})
	return l.(*scanLock)
}

// hold starts watching the scan that has just got its turn, and returns how to end it.
func (svc *Service) hold(ctx context.Context, l *scanLock, databaseID string) (release func()) {
	l.mu.Lock()
	l.started, l.table, l.skipped = time.Now(), "", false
	l.mu.Unlock()

	var mu sync.Mutex
	var overdue *time.Timer
	done := false
	stop := context.AfterFunc(ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		if done {
			return
		}
		overdue = time.AfterFunc(overdueAfter, func() {
			svc.telemetry.Emit(context.WithoutCancel(ctx), "SCAN_STUCK", "diffengine", telemetry.Error, &databaseID,
				"a scan does not stop although its time is over ("+l.describe()+"). This database is not watched until it ends; restart FinDiff if this message stays the last one.", nil)
		})
	})
	return func() {
		stop()
		mu.Lock()
		done = true
		if overdue != nil {
			overdue.Stop()
		}
		mu.Unlock()
		l.mu.Lock()
		l.started, l.table = time.Time{}, ""
		if l.silent != nil {
			l.silent.Stop()
			l.silent = nil
		}
		l.mu.Unlock()
		<-l.turn
	}
}

// readingTable notes which table the running scan reads, and reports it when the table gives
// no answer for a long time: usually somebody has locked it, and the tables after it have to wait.
func (svc *Service) readingTable(ctx context.Context, databaseID, table string) {
	l := svc.scanLock(databaseID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.silent != nil {
		l.silent.Stop()
	}
	l.table = table
	l.silent = time.AfterFunc(silentAfter, func() {
		svc.telemetry.Emit(context.WithoutCancel(ctx), "TABLE_NOT_ANSWERING", "diffengine", telemetry.Warn, &databaseID,
			fmt.Sprintf("table %s has given no answer for %s. It may be locked by somebody, or very large. The other tables of this database wait for it.", table, silentAfter),
			map[string]interface{}{"table": table})
	})
}

// stillReading is called whenever the table being read has answered.
func (svc *Service) stillReading(databaseID string) {
	l := svc.scanLock(databaseID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.silent != nil {
		l.silent.Reset(silentAfter)
	}
}
