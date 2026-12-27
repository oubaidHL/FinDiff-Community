// SPDX-License-Identifier: AGPL-3.0-only

// Package diffengine turns two point-in-time row sets into INSERT/UPDATE/
// DELETE events. Row hashing and value normalization live in
// internal/adapters/common (shared with the adapters themselves, since the
// same "hash a row consistently" logic underlies both FetchTableHash and
// snapshot comparison); this package is only concerned with orchestrating a
// snapshot and diffing it against the previous one.
package diffengine

import (
	"github.com/networkini/findiff/backend/internal/store"
)

type RowDiff struct {
	RowKey        string
	ChangeType    string // INSERT, UPDATE, DELETE
	OldValuesJSON string
	NewValuesJSON string
}

// DiffRows compares the previous snapshot's rows against the current ones,
// matched by RowKey (see adapters/common.RowKey — a declared primary key
// when available, otherwise the row's own content hash). A row present in
// both with an unchanged hash produces no event.
//
// Rows without a primary key can repeat (two identical fees are two fees), so
// equal keys are counted, not merged: three copies becoming two is one DELETE.
func DiffRows(previous, current []store.SnapshotRow) []RowDiff {
	prevByKey := make(map[string][]store.SnapshotRow, len(previous))
	for _, r := range previous {
		prevByKey[r.RowKey] = append(prevByKey[r.RowKey], r)
	}

	var diffs []RowDiff
	for _, r := range current {
		left := prevByKey[r.RowKey]
		if len(left) == 0 {
			diffs = append(diffs, RowDiff{RowKey: r.RowKey, ChangeType: "INSERT", NewValuesJSON: r.RowDataJSON})
			continue
		}
		if left[0].RowHash != r.RowHash {
			diffs = append(diffs, RowDiff{RowKey: r.RowKey, ChangeType: "UPDATE", OldValuesJSON: left[0].RowDataJSON, NewValuesJSON: r.RowDataJSON})
		}
		prevByKey[r.RowKey] = left[1:]
	}
	// What was not matched is gone.
	for _, r := range previous {
		if left := prevByKey[r.RowKey]; len(left) > 0 {
			diffs = append(diffs, RowDiff{RowKey: r.RowKey, ChangeType: "DELETE", OldValuesJSON: left[0].RowDataJSON})
			prevByKey[r.RowKey] = left[1:]
		}
	}
	return diffs
}

// DiffPageAgainstState is the streaming counterpart to DiffRows: it compares
// one page of freshly-fetched rows against their previously known state
// (looked up by RowKey, scoped to just this page's keys — see
// store.GetRowStatesByKeys) instead of two full in-memory sets. This is what
// lets a multi-billion-row table be scanned in fixed-size batches rather
// than loaded whole into memory. DELETE detection is deliberately not done
// here: a row missing from the source table can only be discovered after
// every page has been scanned — see store.ListStaleRowStates, called once
// at the end of the full scan in snapshotTable.
func DiffPageAgainstState(currentPage []store.SnapshotRow, previousStates map[string]store.RowState) []RowDiff {
	live := make([]*liveRow, len(currentPage))
	for i, row := range currentPage {
		live[i] = &liveRow{row: rowValues(row.RowDataJSON), hash: row.RowHash}
	}
	diffs, _ := diffPageTracked(currentPage, live, previousStates, nil)
	return diffs
}

// diffPageTracked is DiffPageAgainstState that also reports how many rows were
// re-baselined: rows whose hash changed only because the table gained or lost
// columns, with no change in any value they still share. Without this, one
// ALTER TABLE makes every row look UPDATEd (a "diff storm" that floods the
// timeline and alerts and hides the changes that matter). The schema change
// itself is reported by the schema tracker. live are the same rows as
// currentPage, with their exact values.
func diffPageTracked(currentPage []store.SnapshotRow, live []*liveRow, previousStates map[string]store.RowState, key []string) (diffs []RowDiff, absorbed tally) {
	for i, row := range currentPage {
		prev, existed := previousStates[row.RowKey]
		switch {
		case !existed:
			diffs = append(diffs, RowDiff{RowKey: row.RowKey, ChangeType: "INSERT", NewValuesJSON: row.RowDataJSON})
		case prev.RowHash != row.RowHash:
			if how := compareStored(prev, live[i].row, live[i].whole, key); how != different {
				absorbed.count(how)
				continue
			}
			diffs = append(diffs, RowDiff{RowKey: row.RowKey, ChangeType: "UPDATE", OldValuesJSON: prev.RowDataJSON, NewValuesJSON: row.RowDataJSON})
		}
	}
	return diffs, absorbed
}

// compareStored compares a known row with the row read now, see storedRow.compare. What it cannot
// parse counts as changed: a missed change is worse than a spurious one.
func compareStored(prev store.RowState, row, whole map[string]interface{}, key []string) sameness {
	stored, err := parseStored(prev.RowHash, prev.RowDataJSON)
	if err != nil {
		return different
	}
	return stored.compare(row, whole, key)
}
