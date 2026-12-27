// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "findiff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	id, err := st.CreateMonitoredDatabase(context.Background(), MonitoredDatabase{Name: "PROD", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 900, IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	return st, id
}

// Times are stored as text in UTC. A time with another offset must be turned into UTC first, or
// "10:00+02:00" is compared as if it were 10:00 UTC.
func TestTimesWithAnOffsetAreComparedInUTC(t *testing.T) {
	ctx := context.Background()
	st, id := testStore(t)
	paris := time.FixedZone("", 2*3600)
	at := time.Date(2026, 7, 1, 8, 30, 0, 0, time.UTC) // 10:30 in Paris
	from, to := time.Date(2026, 7, 1, 10, 0, 0, 0, paris), time.Date(2026, 7, 1, 11, 0, 0, 0, paris)

	if err := st.InsertDiffEvent(ctx, &DiffEvent{DatabaseID: id, TableName: "T", ChangeType: "UPDATE", DetectedAt: at}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.CountDiffEvents(ctx, DiffEventFilter{DatabaseID: id, From: &from, To: &to}); err != nil || n != 1 {
		t.Errorf("counted %d (%v), want the change at 10:30 between 10:00 and 11:00", n, err)
	}

	if _, err := st.CreateExpectedChange(ctx, ExpectedChange{DatabaseID: id, Description: "release", ExpectedFrom: from, ExpectedTo: to}); err != nil {
		t.Fatal(err)
	}
	if e, err := st.FindActiveExpectedChange(ctx, id, "T", at, at); err != nil || e == nil {
		t.Errorf("the announced change does not cover 10:30 (%v)", err)
	}
	if e, _ := st.FindActiveExpectedChange(ctx, id, "T", at.Add(2*time.Hour), at.Add(2*time.Hour)); e != nil {
		t.Error("the announced change covers 12:30, after its end")
	}

	if err := st.DeleteMonitoredDatabase(ctx, id); err != nil {
		t.Fatal(err)
	}
	if left, _ := st.ListExpectedChanges(ctx, id); len(left) != 0 {
		t.Error("the announced changes of a deleted database stay behind")
	}
}

func TestDeleteVeryManyDigestItems(t *testing.T) {
	ctx := context.Background()
	st, _ := testStore(t)
	const n = 33000 // more than SQLite takes in one statement
	if _, err := st.db.Exec(`WITH RECURSIVE s(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM s WHERE i < ?)
		INSERT INTO alert_digest_queue (id, channel_id, payload_json, created_at) SELECT 'i'||i, 'c', '{}', '2026-01-01' FROM s`, n); err != nil {
		t.Fatal(err)
	}
	items, err := st.ListDigestItems(ctx, "c")
	if err != nil || len(items) != n {
		t.Fatal(len(items), err)
	}
	ids := make([]string, n)
	for i := range items {
		ids[i] = items[i].ID
	}
	if err := st.DeleteDigestItems(ctx, ids); err != nil {
		t.Fatalf("sent alerts stay in the queue and are sent again: %v", err)
	}
	if left, _ := st.CountDigestItems(ctx); left != 0 {
		t.Errorf("%d left", left)
	}
}
