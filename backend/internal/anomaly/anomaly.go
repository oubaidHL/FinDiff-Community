// SPDX-License-Identifier: AGPL-3.0-only

// Package anomaly flags unusual change activity on a monitored table by
// comparing the current scan's batch of changes with that table's own history.
//
// It is deliberately simple and explainable (median/MAD volume threshold,
// hour-of-day coverage) rather than a trained model: every alert can state
// exactly what was observed and what was typical, and it stays silent until
// there is enough history to say anything meaningful.
package anomaly

import (
	"fmt"
	"math"
	"sort"
	"time"
)

const (
	KindVolumeSpike = "ANOMALY_VOLUME_SPIKE"
	KindUnusualHour = "ANOMALY_UNUSUAL_HOUR"

	// BatchGap: events closer together than this belong to the same batch
	// (one scan's worth of changes).
	BatchGap = 5 * time.Minute

	minBatchesVolume = 5  // history needed before judging volume
	minBatchesHour   = 8  // history needed before judging timing
	absoluteFloor    = 25 // never flag a volume spike below this many changes
	ratioFloor       = 3.0
	madK             = 5.0 // threshold = median + madK * scaled MAD
)

// Batch is a cluster of changes detected together.
type Batch struct {
	Start time.Time
	Size  int
}

type Finding struct {
	Kind     string
	Observed float64
	Typical  float64
	Detail   string
}

// Minute is one minute-bucket of historical events, the unit the store
// returns so a table with millions of events costs at most one row per minute.
type Minute struct {
	At    time.Time
	Count int
}

// ClusterBatches groups time-ordered minute buckets into batches: a gap of
// more than BatchGap starts a new batch.
func ClusterBatches(minutes []Minute) []Batch {
	if len(minutes) == 0 {
		return nil
	}
	sorted := append([]Minute(nil), minutes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })

	var out []Batch
	cur := Batch{Start: sorted[0].At, Size: sorted[0].Count}
	last := sorted[0].At
	for _, m := range sorted[1:] {
		if m.At.Sub(last) > BatchGap {
			out = append(out, cur)
			cur = Batch{Start: m.At, Size: 0}
		}
		cur.Size += m.Count
		last = m.At
	}
	return append(out, cur)
}

func median(xs []float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	n := len(s)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// Usual says what is typical in the history of a value, and from where on a new one is unusual: five
// scaled median absolute deviations above the median, but at least three times the median and at
// least floor.
func Usual(history []float64, floor float64) (typical, threshold float64) {
	typical = median(history)
	devs := make([]float64, len(history))
	for i, v := range history {
		devs[i] = math.Abs(v - typical)
	}
	mad := median(devs) * 1.4826 // scaled to be comparable with a standard deviation
	return typical, max(typical+madK*mad, typical*ratioFloor, floor)
}

// hourDistance is the circular distance between two hours of day (23 and 0 are 1 apart).
func hourDistance(a, b int) int {
	d := a - b
	if d < 0 {
		d = -d
	}
	if d > 12 {
		d = 24 - d
	}
	return d
}

// Evaluate judges the current batch against history (batches that ended
// before it). It returns no findings when history is too thin to judge.
func Evaluate(history []Batch, current Batch) []Finding {
	var findings []Finding

	if len(history) >= minBatchesVolume {
		sizes := make([]float64, len(history))
		for i, b := range history {
			sizes[i] = float64(b.Size)
		}
		med, threshold := Usual(sizes, absoluteFloor)
		if float64(current.Size) > threshold {
			findings = append(findings, Finding{
				Kind:     KindVolumeSpike,
				Observed: float64(current.Size),
				Typical:  med,
				Detail:   fmt.Sprintf("%d changes in one scan; this table usually has about %.0f (threshold %.0f, based on %d earlier batches)", current.Size, med, threshold, len(history)),
			})
		}
	}

	if len(history) >= minBatchesHour {
		h := current.Start.UTC().Hour()
		seen := false
		for _, b := range history {
			if hourDistance(h, b.Start.UTC().Hour()) <= 1 {
				seen = true
				break
			}
		}
		if !seen {
			findings = append(findings, Finding{
				Kind:     KindUnusualHour,
				Observed: float64(h),
				Typical:  -1,
				Detail:   fmt.Sprintf("%d change(s) at %02d:00 UTC; none of this table's %d earlier batches happened within an hour of that time of day", current.Size, h, len(history)),
			})
		}
	}
	return findings
}
