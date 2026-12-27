// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"
	"time"
)

// Events are written through the real InsertDiffEvent path so the test sees the
// exact timestamp text the application stores. A previous version of the
// bucketing query used strftime, which cannot parse that text and silently
// returned no history.
func TestEventMinuteBucketsOnRealStoredTimestamps(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	base := time.Date(2026, 10, 1, 2, 7, 0, 0, time.UTC)
	add := func(table string, at time.Time, n int) {
		for i := 0; i < n; i++ {
			e := DiffEvent{DatabaseID: "db1", TableName: table, ChangeType: "UPDATE", RowPrimaryKey: NewID(), DetectedAt: at.Add(time.Duration(i) * time.Millisecond)}
			if err := s.InsertDiffEvent(ctx, &e); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("RATES", base, 3)                                 // 02:07
	add("RATES", base.Add(time.Minute+13*time.Second), 2) // 02:08
	add("RATES", base.Add(24*time.Hour), 4)               // next day 02:07
	add("OTHER", base, 9)                                 // different table: must not leak in

	got, err := s.EventMinuteBuckets(ctx, "db1", "RATES", base.Add(-time.Hour), base.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := []MinuteCount{
		{At: time.Date(2026, 10, 1, 2, 7, 0, 0, time.UTC), Count: 3},
		{At: time.Date(2026, 10, 1, 2, 8, 0, 0, time.UTC), Count: 2},
		{At: time.Date(2026, 10, 2, 2, 7, 0, 0, time.UTC), Count: 4},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d buckets, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if !got[i].At.Equal(want[i].At) || got[i].Count != want[i].Count {
			t.Errorf("bucket %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// the window is [from, before): events at/after `before` are excluded
	got, _ = s.EventMinuteBuckets(ctx, "db1", "RATES", base.Add(-time.Hour), base.Add(24*time.Hour))
	if len(got) != 2 {
		t.Fatalf("`before` must be exclusive of later events, got %+v", got)
	}
}
