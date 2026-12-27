// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestDatabaseAttention(t *testing.T) {
	now := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	dbs := []store.DashDatabase{
		{ID: "ok", Name: "ok", Active: true, IntervalSeconds: 900, CreatedAt: now.AddDate(0, -1, 0), LastScanAt: ago(5 * time.Minute)},
		{ID: "stale", Name: "stale", Active: true, IntervalSeconds: 900, CreatedAt: now.AddDate(0, -1, 0), LastScanAt: ago(2 * time.Hour)},
		{ID: "never", Name: "never", Active: true, IntervalSeconds: 900, CreatedAt: now.Add(-3 * time.Hour)},
		{ID: "new", Name: "new", Active: true, IntervalSeconds: 900, CreatedAt: now.Add(-2 * time.Minute)}, // too young to judge
		{ID: "paused", Name: "paused", Active: false, IntervalSeconds: 900, CreatedAt: now.AddDate(0, -1, 0), ScanErrors24h: 9},
		{ID: "err", Name: "err", Active: true, IntervalSeconds: 900, CreatedAt: now.AddDate(0, -1, 0), LastScanAt: ago(time.Minute), ScanErrors24h: 2, LastScanError: "refused", Anomalies7d: 1},
	}
	got := map[string][]string{}
	for _, a := range databaseAttention(dbs, now) {
		got[a.DatabaseID] = append(got[a.DatabaseID], a.Kind)
	}
	want := map[string][]string{"stale": {"stale"}, "never": {"never_scanned"}, "err": {"scan_errors", "anomalies"}}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for k, v := range want {
		if len(got[k]) != len(v) || got[k][0] != v[0] {
			t.Fatalf("%s: got %v want %v", k, got[k], v)
		}
	}
}
