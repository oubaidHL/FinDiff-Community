// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"strings"
	"testing"
)

func TestStatisticsAlerts(t *testing.T) {
	p := Payload{Event: EventStatistics, Environment: "dwh", TableLabel: "Sales", TableRaw: "A.T", ChangeType: "STATS_LOCKED",
		Changes: []ChangeField{{ColumnLabel: "Seen", NewValue: "The statistics are locked (ALL)."}, {ColumnLabel: "Expected", NewValue: "Statistics that are not locked."}}}
	want := "*Sales* — locked statistics (dwh)\nSeen: The statistics are locked (ALL).\nExpected: Statistics that are not locked.\n"
	if got := formatBatch([]Payload{p}); got != want {
		t.Errorf("%q", got)
	}
	if got := batchTitle([]Payload{p}); got != "Sales — locked statistics" {
		t.Error(got)
	}
	many := make([]Payload, 12)
	for i := range many {
		many[i] = p
	}
	if got := formatBatch(many); strings.Count(got, "Seen:") != maxDetailedEvents || !strings.Contains(got, "and 2 more") || !strings.Contains(got, "*12 problems*") {
		t.Error(got)
	}
	if got := withoutInformational(many); len(got) != 0 {
		t.Error("statistics never open an incident")
	}
}
