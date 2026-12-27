// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// fakeFeedAdapter is only a ChangeFeedSlot: maintainChangeFeed never reads rows.
type fakeFeedAdapter struct {
	adapters.DBAdapter
	advanced []int64
	advErr   error
	lag      int64
}

func (f *fakeFeedAdapter) AdvanceChangeFeed(_ context.Context, upto int64) error {
	f.advanced = append(f.advanced, upto)
	return f.advErr
}
func (f *fakeFeedAdapter) ChangeFeedLagBytes(context.Context) (int64, error) { return f.lag, nil }

type feedFixture struct {
	t   *testing.T
	st  *store.Store
	svc *Service
	db  string
	ctx context.Context
}

func newFeedFixture(t *testing.T) *feedFixture {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	db, _ := st.CreateMonitoredDatabase(context.Background(), store.MonitoredDatabase{Name: "d", EngineType: "postgres", ConnectionStringEncrypted: "x"})
	return &feedFixture{t: t, st: st, svc: NewService(st, nil, telemetry.New(st), nil, nil), db: db, ctx: context.Background()}
}

func (f *feedFixture) table(name, strategy, cursor string) {
	f.t.Helper()
	id, err := f.st.UpsertTableMapping(f.ctx, store.TableMapping{DatabaseID: f.db, RawTableName: name, IsMonitored: true, ScanStrategy: strategy})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.UpdateTableScanSettings(f.ctx, id, strategy, "", 100, nil, false); err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.UpdateIncrementalScanState(f.ctx, store.TableMapping{ID: id, ScanStrategy: strategy}, cursor, 0); err != nil {
		f.t.Fatal(err)
	}
}

func (f *feedFixture) events(eventType string) int {
	evs, _ := f.st.ListAppEvents(f.ctx, store.AppEventFilter{EventType: eventType, Limit: 50})
	return len(evs)
}

func TestFeedIsConfirmedOnlyToThePositionEveryTableHasPassed(t *testing.T) {
	f := newFeedFixture(t)
	f.table("public.a", "pg_logical", "500")
	f.table("public.b", "pg_logical", "300") // the slowest table decides
	f.table("public.c", "full", "")          // other strategies do not count
	fa := &fakeFeedAdapter{}
	f.svc.maintainChangeFeed(f.ctx, fa, f.db)
	if len(fa.advanced) != 1 || fa.advanced[0] != 300 {
		t.Fatalf("advanced %v, want [300]", fa.advanced)
	}
}

func TestFeedIsNotConfirmedWhileATableStillWaitsForItsBaseline(t *testing.T) {
	// Confirming past a table's baseline scan start would drop changes that table still needs.
	for _, cursor := range []string{"", "0", "not-a-number"} {
		f := newFeedFixture(t)
		f.table("public.a", "pg_logical", "500")
		f.table("public.new", "pg_logical", cursor)
		fa := &fakeFeedAdapter{}
		f.svc.maintainChangeFeed(f.ctx, fa, f.db)
		if len(fa.advanced) != 0 {
			t.Fatalf("cursor %q: the feed was confirmed to %v although a table has no baseline", cursor, fa.advanced)
		}
	}
}

func TestNoFeedTablesMeansTheSlotIsLeftAlone(t *testing.T) {
	f := newFeedFixture(t)
	f.table("public.a", "full", "")
	f.table("public.b", "watermark", "10")
	fa := &fakeFeedAdapter{lag: 5 << 30}
	f.svc.maintainChangeFeed(f.ctx, fa, f.db)
	if len(fa.advanced) != 0 || f.events("CDC_SLOT_LAG") != 0 {
		t.Fatalf("advanced %v, lag events %d", fa.advanced, f.events("CDC_SLOT_LAG"))
	}
}

func TestLagWarningAndAdvanceFailureAreReportedNotFatal(t *testing.T) {
	f := newFeedFixture(t)
	f.table("public.a", "pg_logical", strconv.Itoa(42))
	fa := &fakeFeedAdapter{lag: slotLagWarnBytes + 1, advErr: errors.New("permission denied")}
	f.svc.maintainChangeFeed(f.ctx, fa, f.db)
	if f.events("CDC_SLOT_LAG") != 1 || f.events("CDC_SLOT_ADVANCE_FAILED") != 1 {
		t.Fatalf("lag=%d advanceFailed=%d", f.events("CDC_SLOT_LAG"), f.events("CDC_SLOT_ADVANCE_FAILED"))
	}
	// a small lag stays quiet
	f2 := newFeedFixture(t)
	f2.table("public.a", "pg_logical", "42")
	f2.svc.maintainChangeFeed(f2.ctx, &fakeFeedAdapter{lag: 1 << 20}, f2.db)
	if f2.events("CDC_SLOT_LAG") != 0 {
		t.Fatal("a small lag raised a warning")
	}
}

func TestAnAdapterWithoutAFeedIsIgnored(t *testing.T) {
	f := newFeedFixture(t)
	f.table("public.a", "pg_logical", "42")
	f.svc.maintainChangeFeed(f.ctx, struct{ adapters.DBAdapter }{}, f.db) // must not panic
}
