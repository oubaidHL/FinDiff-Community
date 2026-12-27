// SPDX-License-Identifier: AGPL-3.0-only

// Package notify dispatches alerts when a monitored change is detected.
// One canonical payload shape (Payload) is built once per diff event and
// then rendered into each channel's own format (Slack blocks, a Teams
// MessageCard, or posted as-is for a generic HTTP webhook).
package notify

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
)

type ChangeField struct {
	ColumnLabel string `json:"column_label"`
	OldValue    string `json:"old_value,omitempty"`
	NewValue    string `json:"new_value,omitempty"`
}

type Payload struct {
	Event       string        `json:"event"`
	Environment string        `json:"environment"`
	Category    string        `json:"category"`
	TableLabel  string        `json:"table_label"`
	TableRaw    string        `json:"table_raw"`
	ChangeType  string        `json:"change_type"`
	Changes     []ChangeField `json:"changes"`
	Timestamp   time.Time     `json:"timestamp"`
}

// BuildPayload turns one diff_event into the canonical webhook shape.
// columnLabels maps raw column name -> business label (from column_mappings);
// a column with no mapping falls back to its raw name so the payload is
// still useful before a database is fully mapped.
func BuildPayload(event store.DiffEvent, environment, tableLabel string, columnLabels map[string]string) Payload {
	oldVals := parseValues(event.OldValuesJSON)
	newVals := parseValues(event.NewValuesJSON)

	var changes []ChangeField
	switch event.ChangeType {
	case "UPDATE":
		changes = diffFields(oldVals, newVals, columnLabels)
	case "INSERT":
		changes = allFields(newVals, columnLabels, false)
	case "DELETE":
		changes = allFields(oldVals, columnLabels, true)
	}

	return Payload{
		Event:       "FINDIFF_CONFIG_CHANGED",
		Environment: environment,
		Category:    event.CategoryPosition,
		TableLabel:  tableLabel,
		TableRaw:    event.TableName,
		ChangeType:  event.ChangeType,
		Changes:     changes,
		Timestamp:   event.DetectedAt,
	}
}

func parseValues(raw string) map[string]string {
	if raw == "" {
		return map[string]string{}
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return map[string]string{}
	}
	return out
}

func label(columnLabels map[string]string, raw string) string {
	if l, ok := columnLabels[raw]; ok && l != "" {
		return l
	}
	return raw
}

func diffFields(oldVals, newVals map[string]string, columnLabels map[string]string) []ChangeField {
	keys := make(map[string]struct{}, len(oldVals)+len(newVals))
	for k := range oldVals {
		keys[k] = struct{}{}
	}
	for k := range newVals {
		keys[k] = struct{}{}
	}

	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)

	var changes []ChangeField
	for _, k := range names {
		if oldVals[k] != newVals[k] {
			changes = append(changes, ChangeField{ColumnLabel: label(columnLabels, k), OldValue: common.ShowNull(oldVals[k]), NewValue: common.ShowNull(newVals[k])})
		}
	}
	return changes
}

func allFields(values map[string]string, columnLabels map[string]string, isOld bool) []ChangeField {
	names := make([]string, 0, len(values))
	for k := range values {
		names = append(names, k)
	}
	sort.Strings(names)

	changes := make([]ChangeField, 0, len(names))
	for _, k := range names {
		if isOld {
			changes = append(changes, ChangeField{ColumnLabel: label(columnLabels, k), OldValue: common.ShowNull(values[k])})
		} else {
			changes = append(changes, ChangeField{ColumnLabel: label(columnLabels, k), NewValue: common.ShowNull(values[k])})
		}
	}
	return changes
}
