// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"
	"time"
)

func seedEvents(t *testing.T, s *Store, db string, n int) []string {
	t.Helper()
	ids := make([]string, n)
	base := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	for i := range ids {
		e := DiffEvent{DatabaseID: db, TableName: "T", ChangeType: "UPDATE", RowPrimaryKey: NewID(), DetectedAt: base.Add(time.Duration(i) * time.Minute)}
		if err := s.InsertDiffEvent(context.Background(), &e); err != nil {
			t.Fatal(err)
		}
		ids[i] = e.ID
	}
	return ids
}

func list(t *testing.T, s *Store, f DiffEventFilter) ([]DiffEvent, int64) {
	t.Helper()
	ev, err := s.ListDiffEvents(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.CountDiffEvents(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(ev)) != n && f.Limit == 0 {
		t.Fatalf("list returned %d rows but count says %d for the same filter", len(ev), n)
	}
	return ev, n
}

func str(s string) *string { return &s }

func TestUntouchedEventsAreOpenWithNoReviewData(t *testing.T) {
	s, _ := Open(t.TempDir())
	defer s.Close()
	seedEvents(t, s, "db", 3)
	ev, n := list(t, s, DiffEventFilter{DatabaseID: "db"})
	if n != 3 {
		t.Fatalf("count = %d", n)
	}
	for _, e := range ev {
		if e.ReviewStatus != ReviewOpen || e.Assignee != "" || e.TicketRef != "" || e.CommentCount != 0 {
			t.Fatalf("untouched event should be a plain open event: %+v", e)
		}
	}
}

func TestReviewFiltersAndCountsAgree(t *testing.T) {
	ctx := context.Background()
	s, _ := Open(t.TempDir())
	defer s.Close()
	ids := seedEvents(t, s, "db", 5)

	if err := s.UpsertEventReview(ctx, ids[0], EventReviewUpdate{Status: str(ReviewAcknowledged)}, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertEventReview(ctx, ids[1], EventReviewUpdate{Assignee: str("bob"), TicketRef: str("FIDI-9")}, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertEventReview(ctx, ids[2], EventReviewUpdate{Status: str(ReviewAcknowledged), Assignee: str("bob")}, "alice"); err != nil {
		t.Fatal(err)
	}

	_, open := list(t, s, DiffEventFilter{DatabaseID: "db", Review: ReviewOpen})
	_, ack := list(t, s, DiffEventFilter{DatabaseID: "db", Review: ReviewAcknowledged})
	mine, nBob := list(t, s, DiffEventFilter{DatabaseID: "db", Assignee: "bob"})
	_, all := list(t, s, DiffEventFilter{DatabaseID: "db"})
	if open != 3 || ack != 2 || nBob != 2 || all != 5 {
		t.Fatalf("open=%d ack=%d bob=%d all=%d, want 3/2/2/5", open, ack, nBob, all)
	}
	for _, e := range mine {
		if e.Assignee != "bob" {
			t.Fatalf("assignee filter leaked %+v", e)
		}
	}
	// combined filters narrow further, and count still matches list
	_, both := list(t, s, DiffEventFilter{DatabaseID: "db", Review: ReviewAcknowledged, Assignee: "bob"})
	if both != 1 {
		t.Fatalf("acknowledged+bob = %d, want 1", both)
	}
	// existing filters still work alongside the join
	_, byTable := list(t, s, DiffEventFilter{DatabaseID: "db", TableName: "T", ChangeType: "UPDATE", Review: ReviewOpen})
	if byTable != 3 {
		t.Fatalf("existing filters broke with the join: %d", byTable)
	}
}

func TestPartialUpdatesKeepOtherFields(t *testing.T) {
	ctx := context.Background()
	s, _ := Open(t.TempDir())
	defer s.Close()
	id := seedEvents(t, s, "db", 1)[0]

	_ = s.UpsertEventReview(ctx, id, EventReviewUpdate{Assignee: str("bob"), TicketRef: str("FIDI-1")}, "a")
	_ = s.UpsertEventReview(ctx, id, EventReviewUpdate{Status: str(ReviewAcknowledged)}, "b")
	ev, _ := list(t, s, DiffEventFilter{DatabaseID: "db"})
	e := ev[0]
	if e.ReviewStatus != ReviewAcknowledged || e.Assignee != "bob" || e.TicketRef != "FIDI-1" || e.AcknowledgedBy != "b" {
		t.Fatalf("a status-only update must not wipe assignee/ticket: %+v", e)
	}
	// clearing a field explicitly (empty string) works, distinct from "not provided"
	_ = s.UpsertEventReview(ctx, id, EventReviewUpdate{Assignee: str("")}, "c")
	ev, _ = list(t, s, DiffEventFilter{DatabaseID: "db"})
	if ev[0].Assignee != "" || ev[0].TicketRef != "FIDI-1" {
		t.Fatalf("explicit clear failed: %+v", ev[0])
	}
	// editing other fields afterwards must not change WHO acknowledged it
	if ev[0].AcknowledgedBy != "b" {
		t.Fatalf("acknowledged_by drifted to the last editor: %q (want b)", ev[0].AcknowledgedBy)
	}
	// re-acknowledging an already acknowledged event keeps the original acknowledger
	_ = s.UpsertEventReview(ctx, id, EventReviewUpdate{Status: str(ReviewAcknowledged)}, "z")
	ev, _ = list(t, s, DiffEventFilter{DatabaseID: "db"})
	if ev[0].AcknowledgedBy != "b" {
		t.Fatalf("a repeated acknowledge stole the credit: %q", ev[0].AcknowledgedBy)
	}
	// reopening clears it; acknowledging again credits the new person
	_ = s.UpsertEventReview(ctx, id, EventReviewUpdate{Status: str(ReviewOpen)}, "y")
	ev, _ = list(t, s, DiffEventFilter{DatabaseID: "db"})
	if ev[0].AcknowledgedBy != "" || ev[0].ReviewStatus != ReviewOpen {
		t.Fatalf("reopen should clear the acknowledger: %+v", ev[0])
	}
	_ = s.UpsertEventReview(ctx, id, EventReviewUpdate{Status: str(ReviewAcknowledged)}, "x")
	ev, _ = list(t, s, DiffEventFilter{DatabaseID: "db"})
	if ev[0].AcknowledgedBy != "x" {
		t.Fatalf("after reopen + acknowledge the new person should be credited: %q", ev[0].AcknowledgedBy)
	}
}

func TestBulkAcknowledgeKeepsAssignmentAndIgnoresUnknownIDs(t *testing.T) {
	ctx := context.Background()
	s, _ := Open(t.TempDir())
	defer s.Close()
	ids := seedEvents(t, s, "db", 4)
	_ = s.UpsertEventReview(ctx, ids[0], EventReviewUpdate{Assignee: str("bob")}, "a")

	n, err := s.AcknowledgeEvents(ctx, []string{ids[0], ids[1], ids[2], "does-not-exist"}, "alice")
	if err != nil || n != 3 {
		t.Fatalf("acknowledged = %d, %v; want 3 (unknown id ignored)", n, err)
	}
	_, ack := list(t, s, DiffEventFilter{DatabaseID: "db", Review: ReviewAcknowledged})
	_, open := list(t, s, DiffEventFilter{DatabaseID: "db", Review: ReviewOpen})
	if ack != 3 || open != 1 {
		t.Fatalf("ack=%d open=%d, want 3/1", ack, open)
	}
	ev, _ := list(t, s, DiffEventFilter{DatabaseID: "db", Assignee: "bob"})
	if len(ev) != 1 || ev[0].ReviewStatus != ReviewAcknowledged || ev[0].AcknowledgedBy != "alice" {
		t.Fatalf("bulk acknowledge must keep the assignee and credit the acknowledger: %+v", ev)
	}
	// a second bulk acknowledge by someone else must not re-credit already acknowledged events
	_, _ = s.AcknowledgeEvents(ctx, []string{ids[0], ids[3]}, "carol")
	all, _ := list(t, s, DiffEventFilter{DatabaseID: "db"})
	by := map[string]string{}
	for _, e := range all {
		by[e.ID] = e.AcknowledgedBy
	}
	if by[ids[0]] != "alice" || by[ids[3]] != "carol" {
		t.Fatalf("bulk re-acknowledge credit wrong: %+v", by)
	}
	if n, _ := s.AcknowledgeEvents(ctx, nil, "x"); n != 0 {
		t.Fatal("empty list must be a no-op")
	}
}

func TestCommentsAreOrderedCountedAndPerEvent(t *testing.T) {
	ctx := context.Background()
	s, _ := Open(t.TempDir())
	defer s.Close()
	ids := seedEvents(t, s, "db", 2)
	if _, err := s.AddEventComment(ctx, ids[0], "alice", "approved in CAB-12"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddEventComment(ctx, ids[0], "bob", "confirmed with finance"); err != nil {
		t.Fatal(err)
	}
	cs, _ := s.ListEventComments(ctx, ids[0])
	if len(cs) != 2 || cs[0].Author != "alice" || cs[1].Author != "bob" {
		t.Fatalf("comments = %+v", cs)
	}
	if other, _ := s.ListEventComments(ctx, ids[1]); len(other) != 0 {
		t.Fatal("comments leaked between events")
	}
	ev, _ := list(t, s, DiffEventFilter{DatabaseID: "db"})
	counts := map[string]int{}
	for _, e := range ev {
		counts[e.ID] = e.CommentCount
	}
	if counts[ids[0]] != 2 || counts[ids[1]] != 0 {
		t.Fatalf("comment counts wrong: %+v", counts)
	}
}

func TestOrphanedReviewsArePrunedWithTheirEvents(t *testing.T) {
	ctx := context.Background()
	s, _ := Open(t.TempDir())
	defer s.Close()
	ids := seedEvents(t, s, "db", 2)
	_ = s.UpsertEventReview(ctx, ids[0], EventReviewUpdate{Status: str(ReviewAcknowledged)}, "a")
	_, _ = s.AddEventComment(ctx, ids[0], "a", "note")
	_ = s.UpsertEventReview(ctx, ids[1], EventReviewUpdate{Status: str(ReviewAcknowledged)}, "a")

	if _, err := s.DB().ExecContext(ctx, `DELETE FROM diff_events WHERE id = ?`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneOrphanEventReviews(ctx); err != nil {
		t.Fatal(err)
	}
	var reviews, comments int
	_ = s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM event_reviews`).Scan(&reviews)
	_ = s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM event_comments`).Scan(&comments)
	if reviews != 1 || comments != 0 {
		t.Fatalf("reviews=%d comments=%d, want 1/0 (only the surviving event's review)", reviews, comments)
	}
}

// Deleting a monitored database must take everything derived from it, including
// the tables added after the original delete logic was written.
func TestDeleteMonitoredDatabaseRemovesAllDerivedData(t *testing.T) {
	ctx := context.Background()
	s, _ := Open(t.TempDir())
	defer s.Close()
	ids := seedEvents(t, s, "gone", 1)
	keep := seedEvents(t, s, "keep", 1)
	_ = s.UpsertEventReview(ctx, ids[0], EventReviewUpdate{Status: str(ReviewAcknowledged)}, "a")
	_, _ = s.AddEventComment(ctx, ids[0], "a", "c")
	_ = s.UpsertEventReview(ctx, keep[0], EventReviewUpdate{Status: str(ReviewAcknowledged)}, "a")
	_ = s.SaveSchemaBaseline(ctx, "gone", "[]")
	_ = s.InsertSchemaChanges(ctx, []SchemaChangeRow{{DatabaseID: "gone", TableName: "T", Kind: "TABLE_ADDED"}})
	_ = s.InsertAnomaly(ctx, AnomalyRow{DatabaseID: "gone", TableName: "T", Kind: "ANOMALY_VOLUME_SPIKE", Detail: "x"})
	_ = s.InsertScanRun(ctx, ScanRun{DatabaseID: "gone", TableName: "T"})
	if _, err := s.CreateDriftWatch(ctx, DriftWatch{Name: "w1", DatabaseAID: "gone", DatabaseBID: "keep", IntervalMinutes: 60, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateDriftWatch(ctx, DriftWatch{Name: "w2", DatabaseAID: "keep", DatabaseBID: "gone", IntervalMinutes: 60, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateDriftWatch(ctx, DriftWatch{Name: "unrelated", DatabaseAID: "keep", DatabaseBID: "keep2", IntervalMinutes: 60, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteMonitoredDatabase(ctx, "gone"); err != nil {
		t.Fatalf("DeleteMonitoredDatabase: %v", err)
	}

	count := func(q string, args ...interface{}) int {
		var n int
		if err := s.DB().QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, c := range []struct{ name, q string }{
		{"diff_events", `SELECT COUNT(*) FROM diff_events WHERE database_id = 'gone'`},
		{"schema_baselines", `SELECT COUNT(*) FROM schema_baselines WHERE database_id = 'gone'`},
		{"schema_changes", `SELECT COUNT(*) FROM schema_changes WHERE database_id = 'gone'`},
		{"anomalies", `SELECT COUNT(*) FROM anomalies WHERE database_id = 'gone'`},
		{"scan_runs", `SELECT COUNT(*) FROM scan_runs WHERE database_id = 'gone'`},
	} {
		if n := count(c.q); n != 0 {
			t.Errorf("%s: %d rows left behind for the deleted database", c.name, n)
		}
	}
	if n := count(`SELECT COUNT(*) FROM event_reviews WHERE event_id = ?`, ids[0]); n != 0 {
		t.Error("review of a deleted event was left behind")
	}
	if n := count(`SELECT COUNT(*) FROM event_comments WHERE event_id = ?`, ids[0]); n != 0 {
		t.Error("comment of a deleted event was left behind")
	}
	if n := count(`SELECT COUNT(*) FROM event_reviews WHERE event_id = ?`, keep[0]); n != 1 {
		t.Error("another database's review was wrongly deleted")
	}
	watches, _ := s.ListDriftWatches(ctx)
	if len(watches) != 1 || watches[0].Name != "unrelated" {
		t.Errorf("drift watches touching the deleted database (either side) must go, unrelated ones stay: %+v", watches)
	}
}
