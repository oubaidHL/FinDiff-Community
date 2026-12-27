// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"sort"
	"testing"

	"github.com/networkini/findiff/backend/internal/store"
)

func byType(diffs []RowDiff) map[string][]RowDiff {
	out := map[string][]RowDiff{}
	for _, d := range diffs {
		out[d.ChangeType] = append(out[d.ChangeType], d)
	}
	return out
}

func TestDiffRowsDetectsInsertUpdateDelete(t *testing.T) {
	previous := []store.SnapshotRow{
		{RowKey: "pk:1", RowHash: "hash-a", RowDataJSON: `{"id":"1","rate":"4.50"}`},
		{RowKey: "pk:2", RowHash: "hash-b", RowDataJSON: `{"id":"2","rate":"5.00"}`},
	}
	current := []store.SnapshotRow{
		{RowKey: "pk:1", RowHash: "hash-a", RowDataJSON: `{"id":"1","rate":"4.50"}`},  // unchanged
		{RowKey: "pk:2", RowHash: "hash-b2", RowDataJSON: `{"id":"2","rate":"5.20"}`}, // updated
		{RowKey: "pk:3", RowHash: "hash-c", RowDataJSON: `{"id":"3","rate":"6.00"}`},  // inserted
		// pk:2's old row is gone from "current" implicitly replaced; pk:4 removed below by omission from previous
	}

	diffs := DiffRows(previous, current)
	grouped := byType(diffs)

	if len(grouped["INSERT"]) != 1 || grouped["INSERT"][0].RowKey != "pk:3" {
		t.Fatalf("expected exactly one INSERT for pk:3, got %+v", grouped["INSERT"])
	}
	if len(grouped["UPDATE"]) != 1 || grouped["UPDATE"][0].RowKey != "pk:2" {
		t.Fatalf("expected exactly one UPDATE for pk:2, got %+v", grouped["UPDATE"])
	}
	if grouped["UPDATE"][0].OldValuesJSON != `{"id":"2","rate":"5.00"}` {
		t.Errorf("expected UPDATE to carry old values, got %q", grouped["UPDATE"][0].OldValuesJSON)
	}
	if len(grouped["DELETE"]) != 0 {
		t.Fatalf("expected no deletes, got %+v", grouped["DELETE"])
	}
	if len(diffs) != 2 {
		t.Fatalf("unchanged row pk:1 should not produce a diff event, got %d total diffs", len(diffs))
	}
}

func TestDiffRowsDetectsDelete(t *testing.T) {
	previous := []store.SnapshotRow{
		{RowKey: "pk:1", RowHash: "hash-a", RowDataJSON: `{"id":"1"}`},
		{RowKey: "pk:2", RowHash: "hash-b", RowDataJSON: `{"id":"2"}`},
	}
	current := []store.SnapshotRow{
		{RowKey: "pk:1", RowHash: "hash-a", RowDataJSON: `{"id":"1"}`},
	}

	diffs := DiffRows(previous, current)
	if len(diffs) != 1 || diffs[0].ChangeType != "DELETE" || diffs[0].RowKey != "pk:2" {
		t.Fatalf("expected a single DELETE for pk:2, got %+v", diffs)
	}
	if diffs[0].OldValuesJSON != `{"id":"2"}` {
		t.Errorf("expected DELETE to carry old values, got %q", diffs[0].OldValuesJSON)
	}
}

func TestDiffRowsNoPrimaryKeyFallback(t *testing.T) {
	// Without a declared PK, row identity is the row's own content hash
	// (see adapters/common.RowKey), so a changed row can only appear as a
	// DELETE of the old content plus an INSERT of the new content — there is
	// no way to prove it's "the same" logical row.
	previous := []store.SnapshotRow{
		{RowKey: "nopk:hash-old", RowHash: "hash-old", RowDataJSON: `{"actor":"system","action":"batch v1"}`},
	}
	current := []store.SnapshotRow{
		{RowKey: "nopk:hash-new", RowHash: "hash-new", RowDataJSON: `{"actor":"system","action":"batch v2"}`},
	}

	diffs := DiffRows(previous, current)
	grouped := byType(diffs)

	if len(grouped["INSERT"]) != 1 || len(grouped["DELETE"]) != 1 {
		t.Fatalf("expected one INSERT and one DELETE (no-PK fallback), got %+v", diffs)
	}
	if len(grouped["UPDATE"]) != 0 {
		t.Fatalf("no-PK rows should never produce an UPDATE, got %+v", grouped["UPDATE"])
	}
}

func TestDiffRowsNoChangesProducesNoEvents(t *testing.T) {
	rows := []store.SnapshotRow{
		{RowKey: "pk:1", RowHash: "hash-a", RowDataJSON: `{"id":"1"}`},
	}
	diffs := DiffRows(rows, rows)
	if len(diffs) != 0 {
		t.Fatalf("expected no diffs for identical snapshots, got %+v", diffs)
	}
}

func TestDiffPageAgainstStateDetectsInsertAndUpdate(t *testing.T) {
	previousStates := map[string]store.RowState{
		"pk:1": {RowKey: "pk:1", RowHash: "hash-a", RowDataJSON: `{"id":"1","rate":"4.50"}`},
		"pk:2": {RowKey: "pk:2", RowHash: "hash-b", RowDataJSON: `{"id":"2","rate":"5.00"}`},
	}
	page := []store.SnapshotRow{
		{RowKey: "pk:1", RowHash: "hash-a", RowDataJSON: `{"id":"1","rate":"4.50"}`},  // unchanged
		{RowKey: "pk:2", RowHash: "hash-b2", RowDataJSON: `{"id":"2","rate":"5.20"}`}, // updated
		{RowKey: "pk:3", RowHash: "hash-c", RowDataJSON: `{"id":"3","rate":"6.00"}`},  // inserted
	}

	diffs := DiffPageAgainstState(page, previousStates)
	grouped := byType(diffs)

	if len(grouped["INSERT"]) != 1 || grouped["INSERT"][0].RowKey != "pk:3" {
		t.Fatalf("expected exactly one INSERT for pk:3, got %+v", grouped["INSERT"])
	}
	if len(grouped["UPDATE"]) != 1 || grouped["UPDATE"][0].RowKey != "pk:2" {
		t.Fatalf("expected exactly one UPDATE for pk:2, got %+v", grouped["UPDATE"])
	}
	if grouped["UPDATE"][0].OldValuesJSON != `{"id":"2","rate":"5.00"}` {
		t.Errorf("expected UPDATE to carry old values, got %q", grouped["UPDATE"][0].OldValuesJSON)
	}
	if len(diffs) != 2 {
		t.Fatalf("unchanged row pk:1 should not produce a diff, got %d total", len(diffs))
	}
}

func TestDiffPageAgainstStateNeverProducesDelete(t *testing.T) {
	// Deletes can only be detected after every page has been scanned (see
	// store.ListStaleRowStates) — a single page never has enough
	// information to know a row is truly gone from the whole table, so this
	// function must never emit one itself.
	previousStates := map[string]store.RowState{
		"pk:1": {RowKey: "pk:1", RowHash: "hash-a", RowDataJSON: `{"id":"1"}`},
	}
	diffs := DiffPageAgainstState(nil, previousStates)
	if len(diffs) != 0 {
		t.Fatalf("expected no diffs from an empty page, got %+v", diffs)
	}
}

func TestDiffRowsOrderIndependent(t *testing.T) {
	previous := []store.SnapshotRow{
		{RowKey: "pk:2", RowHash: "h2", RowDataJSON: `{}`},
		{RowKey: "pk:1", RowHash: "h1", RowDataJSON: `{}`},
	}
	current := []store.SnapshotRow{
		{RowKey: "pk:1", RowHash: "h1", RowDataJSON: `{}`},
		{RowKey: "pk:2", RowHash: "h2", RowDataJSON: `{}`},
	}
	diffs := DiffRows(previous, current)
	sort.Slice(diffs, func(i, j int) bool { return diffs[i].RowKey < diffs[j].RowKey })
	if len(diffs) != 0 {
		t.Fatalf("expected no diffs regardless of input order, got %+v", diffs)
	}
}

func rowState(key, hash, data string) store.RowState {
	return store.RowState{RowKey: key, RowHash: hash, RowDataJSON: data}
}

func TestSchemaChangeDoesNotCauseADiffStorm(t *testing.T) {
	prev := map[string]store.RowState{
		"1": rowState("1", "h-old-1", `{"id":"1","name":"Alice","balance":"10"}`),
		"2": rowState("2", "h-old-2", `{"id":"1","name":"Bob","balance":"20"}`),
		"3": rowState("3", "h-old-3", `not json`),
	}
	cases := []struct {
		name        string
		cur         store.SnapshotRow
		wantUpdate  bool
		wantRebased int
	}{
		{"column added, nothing else changed", store.SnapshotRow{RowKey: "1", RowHash: "new", RowDataJSON: `{"id":"1","name":"Alice","balance":"10","email":"NULL"}`}, false, 1},
		{"column dropped, nothing else changed", store.SnapshotRow{RowKey: "1", RowHash: "new", RowDataJSON: `{"id":"1","name":"Alice"}`}, false, 1},
		{"column renamed (one gone, one new, same data)", store.SnapshotRow{RowKey: "1", RowHash: "new", RowDataJSON: `{"id":"1","name":"Alice","amount":"10"}`}, false, 1},
		{"column added AND a shared value really changed", store.SnapshotRow{RowKey: "1", RowHash: "new", RowDataJSON: `{"id":"1","name":"Alice","balance":"999","email":"NULL"}`}, true, 0},
		{"column dropped AND a shared value changed", store.SnapshotRow{RowKey: "1", RowHash: "new", RowDataJSON: `{"id":"1","name":"Alicia"}`}, true, 0},
		{"same columns, value changed", store.SnapshotRow{RowKey: "1", RowHash: "new", RowDataJSON: `{"id":"1","name":"Alice","balance":"11"}`}, true, 0},
		{"unparseable stored data is treated as changed", store.SnapshotRow{RowKey: "3", RowHash: "new", RowDataJSON: `{"id":"3"}`}, true, 0},
		{"same hash, nothing to report", store.SnapshotRow{RowKey: "1", RowHash: "h-old-1", RowDataJSON: `{"id":"1","name":"Alice","balance":"10"}`}, false, 0},
	}
	for _, c := range cases {
		diffs, absorbed := diffPageTracked([]store.SnapshotRow{c.cur}, []*liveRow{{row: rowValues(c.cur.RowDataJSON)}}, prev, nil)
		rebased := absorbed.Rebaselined
		if (len(diffs) == 1 && diffs[0].ChangeType == "UPDATE") != c.wantUpdate || len(diffs) > 1 || rebased != c.wantRebased {
			t.Errorf("%s: diffs=%v rebaselined=%d (want update=%v rebased=%d)", c.name, diffs, rebased, c.wantUpdate, c.wantRebased)
		}
	}
}

func TestWholeTableAfterAlterTableIsQuietAndKeepsRealEdits(t *testing.T) {
	// 95 rows, every one with a new column; exactly one row also had a real edit.
	prev := map[string]store.RowState{}
	var cur []store.SnapshotRow
	for i := 0; i < 95; i++ {
		k := string(rune('A'+i%26)) + string(rune('a'+i/26))
		prev[k] = rowState(k, "old", `{"id":"`+k+`","v":"1"}`)
		v := "1"
		if i == 42 {
			v = "2"
		}
		cur = append(cur, store.SnapshotRow{RowKey: k, RowHash: "new", RowDataJSON: `{"id":"` + k + `","v":"` + v + `","added":"NULL"}`})
	}
	live := make([]*liveRow, len(cur))
	for i, r := range cur {
		live[i] = &liveRow{row: rowValues(r.RowDataJSON)}
	}
	diffs, absorbed := diffPageTracked(cur, live, prev, nil)
	rebased := absorbed.Rebaselined
	if len(diffs) != 1 || diffs[0].ChangeType != "UPDATE" || rebased != 94 {
		t.Fatalf("want 1 UPDATE and 94 re-baselined, got %d diffs and %d re-baselined", len(diffs), rebased)
	}
	// the exported API used elsewhere behaves the same
	if got := DiffPageAgainstState(cur, prev); len(got) != 1 {
		t.Fatalf("DiffPageAgainstState returned %d events", len(got))
	}
}
