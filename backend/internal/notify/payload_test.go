// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"testing"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestBuildPayloadUpdateShowsOnlyChangedFields(t *testing.T) {
	event := store.DiffEvent{
		TableName:        "TBL_PARAM_RATES",
		CategoryPosition: "Interest Rates",
		ChangeType:       "UPDATE",
		OldValuesJSON:    `{"rate_code":"T2","rate_value":"4.50"}`,
		NewValuesJSON:    `{"rate_code":"T2","rate_value":"5.20"}`,
	}
	columnLabels := map[string]string{"rate_value": "Tier 2 Rate (%)"}

	payload := BuildPayload(event, "PRODUCTION", "Auto-Lease Interest Rates", columnLabels)

	if payload.Event != "FINDIFF_CONFIG_CHANGED" {
		t.Errorf("expected canonical event name, got %q", payload.Event)
	}
	if len(payload.Changes) != 1 {
		t.Fatalf("expected exactly one changed field (rate_code is unchanged), got %+v", payload.Changes)
	}
	c := payload.Changes[0]
	if c.ColumnLabel != "Tier 2 Rate (%)" || c.OldValue != "4.50" || c.NewValue != "5.20" {
		t.Errorf("unexpected change field: %+v", c)
	}
}

func TestBuildPayloadUsesRawNameWhenNoLabel(t *testing.T) {
	event := store.DiffEvent{
		ChangeType:    "UPDATE",
		OldValuesJSON: `{"x":"1"}`,
		NewValuesJSON: `{"x":"2"}`,
	}
	payload := BuildPayload(event, "STAGING", "Some Table", nil)
	if len(payload.Changes) != 1 || payload.Changes[0].ColumnLabel != "x" {
		t.Fatalf("expected unmapped column to fall back to its raw name, got %+v", payload.Changes)
	}
}

func TestBuildPayloadInsertListsAllNewFields(t *testing.T) {
	event := store.DiffEvent{
		ChangeType:    "INSERT",
		NewValuesJSON: `{"a":"1","b":"2"}`,
	}
	payload := BuildPayload(event, "PRODUCTION", "T", nil)
	if len(payload.Changes) != 2 {
		t.Fatalf("expected both new fields listed, got %+v", payload.Changes)
	}
	for _, c := range payload.Changes {
		if c.OldValue != "" {
			t.Errorf("INSERT changes should have no old value, got %+v", c)
		}
	}
}

func TestBuildPayloadDeleteListsAllOldFields(t *testing.T) {
	event := store.DiffEvent{
		ChangeType:    "DELETE",
		OldValuesJSON: `{"a":"1","b":"2"}`,
	}
	payload := BuildPayload(event, "PRODUCTION", "T", nil)
	if len(payload.Changes) != 2 {
		t.Fatalf("expected both old fields listed, got %+v", payload.Changes)
	}
	for _, c := range payload.Changes {
		if c.NewValue != "" {
			t.Errorf("DELETE changes should have no new value, got %+v", c)
		}
	}
}
