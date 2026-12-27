// SPDX-License-Identifier: AGPL-3.0-only

package anomaly

import (
	"testing"
	"time"
)

var day0 = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

// nightly returns n daily batches at the given hour with the given sizes.
func nightly(n, hour int, sizes ...int) []Batch {
	out := make([]Batch, n)
	for i := range out {
		out[i] = Batch{Start: day0.AddDate(0, 0, i).Add(time.Duration(hour) * time.Hour), Size: sizes[i%len(sizes)]}
	}
	return out
}

func at(hour int) time.Time { return day0.AddDate(0, 0, 30).Add(time.Duration(hour) * time.Hour) }

func kinds(fs []Finding) map[string]bool {
	m := map[string]bool{}
	for _, f := range fs {
		m[f.Kind] = true
	}
	return m
}

func TestNormalActivityIsQuiet(t *testing.T) {
	hist := nightly(20, 2, 480, 500, 520, 510, 490)
	if f := Evaluate(hist, Batch{Start: at(2), Size: 530}); len(f) != 0 {
		t.Fatalf("an ordinary batch was flagged: %+v", f)
	}
}

func TestVolumeSpikeIsFlaggedWithContext(t *testing.T) {
	hist := nightly(20, 2, 480, 500, 520, 510, 490)
	f := Evaluate(hist, Batch{Start: at(2), Size: 5000})
	if !kinds(f)[KindVolumeSpike] {
		t.Fatalf("10x volume not flagged: %+v", f)
	}
	for _, x := range f {
		if x.Kind == KindVolumeSpike && (x.Observed != 5000 || x.Typical < 400 || x.Typical > 600) {
			t.Fatalf("finding lacks accurate context: %+v", x)
		}
	}
}

func TestSmallNumbersNeverSpike(t *testing.T) {
	// a table that changes 1-2 rows at a time: 10 rows is 5x typical but still trivial
	hist := nightly(20, 9, 1, 2, 1, 2)
	if f := Evaluate(hist, Batch{Start: at(9), Size: 10}); kinds(f)[KindVolumeSpike] {
		t.Fatalf("absolute floor ignored: %+v", f)
	}
	if f := Evaluate(hist, Batch{Start: at(9), Size: 60}); !kinds(f)[KindVolumeSpike] {
		t.Fatalf("a 30x jump above the floor should be flagged: %+v", f)
	}
}

func TestIdenticalHistoryStillUsesRatioFloor(t *testing.T) {
	hist := nightly(10, 6, 100) // MAD = 0
	if f := Evaluate(hist, Batch{Start: at(6), Size: 250}); kinds(f)[KindVolumeSpike] {
		t.Fatal("2.5x of an unchanging baseline is below the 3x ratio floor")
	}
	if f := Evaluate(hist, Batch{Start: at(6), Size: 400}); !kinds(f)[KindVolumeSpike] {
		t.Fatal("4x of an unchanging baseline should be flagged")
	}
}

func TestNoJudgementWithoutEnoughHistory(t *testing.T) {
	if f := Evaluate(nightly(4, 2, 500), Batch{Start: at(14), Size: 99999}); len(f) != 0 {
		t.Fatalf("4 batches is too little history to judge: %+v", f)
	}
	// 6 batches: enough for volume, not enough for timing
	f := Evaluate(nightly(6, 2, 500), Batch{Start: at(14), Size: 500})
	if kinds(f)[KindUnusualHour] {
		t.Fatalf("timing judged on 6 batches: %+v", f)
	}
	if len(Evaluate(nil, Batch{Start: at(3), Size: 1})) != 0 {
		t.Fatal("no history must produce no findings")
	}
}

func TestUnusualHour(t *testing.T) {
	hist := nightly(12, 2, 50)
	if f := Evaluate(hist, Batch{Start: at(14), Size: 50}); !kinds(f)[KindUnusualHour] {
		t.Fatalf("a 14:00 change on a 02:00-only table should be flagged: %+v", f)
	}
	for _, h := range []int{1, 2, 3} { // within one hour of the usual time
		if f := Evaluate(hist, Batch{Start: at(h), Size: 50}); kinds(f)[KindUnusualHour] {
			t.Errorf("hour %d is within an hour of the usual 02:00 and must not be flagged", h)
		}
	}
	if f := Evaluate(hist, Batch{Start: at(5), Size: 50}); !kinds(f)[KindUnusualHour] {
		t.Error("05:00 is 3h from 02:00 and should be flagged")
	}
}

func TestHourDistanceWrapsAroundMidnight(t *testing.T) {
	if hourDistance(23, 0) != 1 || hourDistance(0, 23) != 1 || hourDistance(22, 1) != 3 || hourDistance(12, 0) != 12 {
		t.Fatal("circular hour distance is wrong")
	}
	hist := nightly(10, 23, 50) // batches at 23:00
	if f := Evaluate(hist, Batch{Start: at(0), Size: 50}); kinds(f)[KindUnusualHour] {
		t.Fatal("00:00 is one hour after 23:00 and must not be flagged")
	}
}

func TestClusterBatches(t *testing.T) {
	m := func(min, n int) Minute { return Minute{At: day0.Add(time.Duration(min) * time.Minute), Count: n} }
	got := ClusterBatches([]Minute{m(0, 10), m(1, 20), m(3, 5), m(60, 7), m(61, 3), m(500, 1)})
	want := []Batch{{Start: day0, Size: 35}, {Start: day0.Add(60 * time.Minute), Size: 10}, {Start: day0.Add(500 * time.Minute), Size: 1}}
	if len(got) != len(want) {
		t.Fatalf("got %d batches, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("batch %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if ClusterBatches(nil) != nil {
		t.Error("empty input should give nil")
	}
	// unsorted input is handled
	if g := ClusterBatches([]Minute{m(61, 3), m(60, 7), m(0, 1)}); len(g) != 2 || g[1].Size != 10 {
		t.Errorf("unsorted input mishandled: %+v", g)
	}
}
