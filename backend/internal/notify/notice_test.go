// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"strings"
	"testing"
)

func TestNoticeReadsAsPlainTextAndNeverPages(t *testing.T) {
	p := Payload{Event: EventNotice, Environment: "prod", ChangeType: "EXPECTED_CHANGE_MISSED", Changes: []ChangeField{{ColumnLabel: "Expected change did not happen", NewValue: "Rate reset"}}}
	if got := formatBatch([]Payload{p}); !strings.Contains(got, "Expected change did not happen (prod)") || !strings.Contains(got, "\nRate reset") {
		t.Fatalf("message: %q", got)
	}
	if got := batchTitle([]Payload{p}); got != "Expected change did not happen (prod)" {
		t.Fatalf("title: %q", got)
	}
	if left := withoutInformational([]Payload{p}); len(left) != 0 {
		t.Fatal("a notice must not open an incident")
	}
}
