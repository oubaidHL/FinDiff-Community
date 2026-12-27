// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestDecideDriftAlertTransitions(t *testing.T) {
	cases := []struct {
		name                                   string
		prevStatus, prevSig, newStatus, newSig string
		wantAlert, wantSig                     string
	}{
		{"first run, clean", DriftStatusPending, "", DriftStatusOK, "", "", ""},
		{"first run finds drift", DriftStatusPending, "", DriftStatusDrift, "s1", DriftAlertDetected, "s1"},
		{"same drift persists: silent", DriftStatusDrift, "s1", DriftStatusDrift, "s1", "", "s1"},
		{"drift content changes", DriftStatusDrift, "s1", DriftStatusDrift, "s2", DriftAlertChanged, "s2"},
		{"drift resolves", DriftStatusDrift, "s2", DriftStatusOK, "", DriftAlertResolved, ""},
		{"clean stays clean: silent", DriftStatusOK, "", DriftStatusOK, "", "", ""},
		{"check starts failing", DriftStatusOK, "", DriftStatusError, "", DriftAlertFailed, ""},
		{"still failing: silent", DriftStatusError, "", DriftStatusError, "", "", ""},
		{"failure keeps the alerted signature", DriftStatusDrift, "s1", DriftStatusError, "", DriftAlertFailed, "s1"},
		{"recovering to the SAME drift after a failure: silent", DriftStatusError, "s1", DriftStatusDrift, "s1", "", "s1"},
		{"recovering to NEW drift after a failure alerts", DriftStatusError, "s1", DriftStatusDrift, "s9", DriftAlertChanged, "s9"},
		{"recovering clean after failure with earlier drift reports resolved", DriftStatusError, "s1", DriftStatusOK, "", DriftAlertResolved, ""},
		{"drift reappears after being resolved alerts again", DriftStatusOK, "", DriftStatusDrift, "s1", DriftAlertDetected, "s1"},
	}
	for _, c := range cases {
		gotAlert, gotSig := decideDriftAlert(c.prevStatus, c.prevSig, c.newStatus, c.newSig)
		if gotAlert != c.wantAlert || gotSig != c.wantSig {
			t.Errorf("%s: got (%q,%q), want (%q,%q)", c.name, gotAlert, gotSig, c.wantAlert, c.wantSig)
		}
	}
}

func TestDriftDue(t *testing.T) {
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	ago := func(m int) *time.Time { t := now.Add(-time.Duration(m) * time.Minute); return &t }
	cases := []struct {
		name string
		w    store.DriftWatch
		want bool
	}{
		{"never run", store.DriftWatch{Enabled: true, IntervalMinutes: 60}, true},
		{"disabled never runs", store.DriftWatch{Enabled: false, IntervalMinutes: 60}, false},
		{"interval not elapsed", store.DriftWatch{Enabled: true, IntervalMinutes: 60, LastRunAt: ago(59)}, false},
		{"exactly due", store.DriftWatch{Enabled: true, IntervalMinutes: 60, LastRunAt: ago(60)}, true},
		{"overdue", store.DriftWatch{Enabled: true, IntervalMinutes: 15, LastRunAt: ago(500)}, true},
	}
	for _, c := range cases {
		if got := driftDue(c.w, now); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
