// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// onEvent is called for every recorded change.
type onEvent func(store.DiffEvent)

func (f onEvent) Broadcast(e store.DiffEvent) { f(e) }

func TestAChangeIsAnnouncedAlthoughTheScanRunsOutOfTime(t *testing.T) {
	f := newScanFixture(t)
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
	}))
	defer srv.Close()
	d := notify.NewDispatcher(f.st, f.svc.box, telemetry.New(f.st))
	if err := d.SaveChannels(f.ctx, []notify.ChannelConfig{{ID: "a", Type: "generic_http", Name: "a", Enabled: true, WebhookURL: srv.URL}}); err != nil {
		t.Fatal(err)
	}
	live := 0
	f.svc.notify, f.svc.broadcast = d, onEvent(func(store.DiffEvent) { live++ })

	id := f.monitor("payments")
	n := scanPageSize + 10
	f.scanPaged(f.ctx, &pagedAdapter{rows: pagedRows(n, "10.00")}, id)
	changed := pagedRows(n, "10.00")
	changed[0]["amount"] = "99.00"
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	r := f.scanPaged(ctx, &pagedAdapter{rows: changed, failPage: 2, onFail: cancel}, id)
	if r.Error == nil || r.DiffCount != 1 {
		t.Fatalf("error %v and %d changes, want an error and 1 change", r.Error, r.DiffCount)
	}
	if live != 1 || len(bodies) != 1 || !strings.Contains(bodies[0], "99.00") {
		t.Fatalf("%d live messages, alerts: %q", live, bodies)
	}
}

func TestAScanStoppedByItsTimeLimitLeavesATrace(t *testing.T) {
	f := newScanFixture(t)
	for _, table := range []string{"a", "b"} {
		f.exec(fmt.Sprintf(`CREATE TABLE %s (id INTEGER PRIMARY KEY, v TEXT)`, table))
		f.exec(fmt.Sprintf(`INSERT INTO %s VALUES (1, 'x')`, table))
		f.monitor(table)
	}
	if _, err := f.svc.SnapshotDatabase(f.ctx, f.db); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE a SET v = 'y'`)
	f.exec(`UPDATE b SET v = 'y'`)
	if _, err := f.st.DB().Exec(`DELETE FROM scan_runs`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	f.svc.broadcast = onEvent(func(store.DiffEvent) { cancel() }) // the time is over after the first table
	_, _ = f.svc.SnapshotDatabase(ctx, f.db)
	var runs, failed int
	if err := f.st.DB().QueryRow(`SELECT COUNT(*), COUNT(NULLIF(error_message, '')) FROM scan_runs`).Scan(&runs, &failed); err != nil {
		t.Fatal(err)
	}
	if runs != 2 || failed != 1 {
		t.Fatalf("%d scans are recorded, %d of them failed; want 2 and 1", runs, failed)
	}

	// a server that cannot be reached any more within the time is written down as well
	if _, err := f.svc.SnapshotDatabase(ctx, f.db); err == nil {
		t.Fatal("a scan without time left should fail")
	}
	f.svc.telemetry.Emit(ctx, "ADAPTER_CONN_FAILED", "test", telemetry.Error, &f.db, "timed out", nil)
	if len(f.messages("ADAPTER_CONN_FAILED")) == 0 {
		t.Fatal("no message says that the time was over")
	}
}

func TestAFailedFullPassStaysDue(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("payments")
	n := scanPageSize + 10
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "watermark", "id", 1, nil, false); err != nil {
		t.Fatal(err)
	}
	rows := pagedRows(n, "1")
	f.scanPaged(f.ctx, &pagedAdapter{rows: rows}, id)
	state := func() (string, int) {
		maps, _ := f.st.ListTableMappings(f.ctx, f.db)
		return maps[0].IncrementalCursor, maps[0].RunsSinceReconcile
	}
	cursor, _ := state()
	f.setPosition(id, cursor, 1) // the full pass is due
	if r := f.scanPaged(f.ctx, &pagedAdapter{rows: rows[1:], failPage: 2}, id); r.Error == nil {
		t.Fatal("the scan should have failed")
	}
	if c, runs := state(); c != cursor || runs != 1 {
		t.Fatalf("after the broken pass: position %q, %d runs; want %q and 1", c, runs, cursor)
	}
	if r := f.scanPaged(f.ctx, &pagedAdapter{rows: rows[1:]}, id); r.Error != nil {
		t.Fatal(r.Error)
	}
	f.wantCounts(0, 0, 1) // only a full pass can see it
}
