// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// FinDiff keeps the last known rows of a table in one of two places: by key in current_row_state,
// or as a copy found by content when the table has no primary key (see store/copy_repo.go). The
// functions here scan tables of the second kind, and carry the rows over when a table gains or
// loses its key, so that such a change of structure is not reported as a change of every row.

// copyPortion is how many rows are written in one transaction. Every other page waits that long.
// (Only tests change it.)
var copyPortion = 5000

// liveRow is a row as it is in the table now.
type liveRow struct {
	row     map[string]interface{} // without the columns switched off in Schema Manager
	whole   map[string]interface{}
	hash    string
	matched bool // found in the copy
}

func liveRows(rows []map[string]interface{}, ignored map[string]bool) []*liveRow {
	out := make([]*liveRow, len(rows))
	for i, whole := range rows {
		r := withoutColumns(whole, ignored)
		out[i] = &liveRow{row: r, whole: whole, hash: common.RowHash(r)}
	}
	return out
}

// liveIndex finds rows that are not matched yet. Equal rows are counted, not merged: two identical
// fees are two fees.
type liveIndex map[string][]*liveRow

func indexLive(live []*liveRow, hashOf func(*liveRow) string) liveIndex {
	idx := liveIndex{}
	for _, l := range live {
		if !l.matched {
			if h := hashOf(l); h != "" {
				idx[h] = append(idx[h], l)
			}
		}
	}
	return idx
}

func (idx liveIndex) has(hash string) bool {
	return slices.ContainsFunc(idx[hash], func(l *liveRow) bool { return !l.matched })
}

func (idx liveIndex) take(hash string) *liveRow {
	for rows := idx[hash]; len(rows) > 0; rows = rows[1:] {
		if !rows[0].matched {
			rows[0].matched = true
			idx[hash] = rows[1:]
			return rows[0]
		}
	}
	return nil
}

// copyMatch is a row of the copy and the same row in the table now, or nil when it is gone.
type copyMatch struct {
	copy  store.CopyRow
	live  *liveRow
	exact bool
}

// matchCopy finds every row of the copy in the table: by its exact content, then (a copy taken by
// 1.1.1) by its rounded content, then by the columns both have, for after a column was added or
// dropped. It hands them to handle in portions, exact ones too only when wanted, with their data only
// when it was needed. Rows of the table that are left without a match are new. absorbed counts
// the rows that only match on some columns.
func (svc *Service) matchCopy(ctx context.Context, snapshotID string, rounded *rounding, live []*liveRow, wantExact bool, handle func([]copyMatch) error) (absorbed tally, err error) {
	exact := indexLive(live, func(l *liveRow) string { return l.hash })
	var left []store.CopyRow
	for after := (store.CopyRow{}); ; {
		page, err := svc.store.ListCopyHashes(ctx, snapshotID, after, copyPortion)
		if err != nil {
			return absorbed, err
		}
		var found []copyMatch
		for _, c := range page {
			if l := exact.take(c.RowHash); l != nil {
				found = append(found, copyMatch{copy: c, live: l, exact: true})
			} else {
				left = append(left, c)
			}
		}
		if wantExact && len(found) > 0 {
			if err := handle(found); err != nil {
				return absorbed, err
			}
		}
		if len(page) < copyPortion {
			break
		}
		after = page[len(page)-1]
	}

	if rounded != nil && len(left) > 0 {
		idx, err := rounded.index(live, common.RowHash)
		if err != nil {
			return absorbed, err
		}
		var found []copyMatch
		left = slices.DeleteFunc(left, func(c store.CopyRow) bool {
			l := idx.take(c.RowHash)
			if l != nil {
				found = append(found, copyMatch{copy: c, live: l})
			}
			return l != nil
		})
		for portion := range slices.Chunk(found, copyPortion) {
			if err := handle(portion); err != nil {
				return absorbed, err
			}
		}
	}

	indexes := map[string][]*sharedIndex{} // by the columns of the copied row
	for portion := range slices.Chunk(left, copyPortion) {
		ids := make([]string, len(portion))
		for i, c := range portion {
			ids[i] = c.ID
		}
		rows, err := svc.store.GetCopyRows(ctx, ids)
		if err != nil {
			return absorbed, err
		}
		found := make([]copyMatch, len(rows))
		for i, c := range rows {
			found[i].copy = c
			stored, err := parseStored(c.RowHash, c.RowDataJSON)
			if err != nil {
				continue // not readable: it counts as gone
			}
			shared := sharedColumns(stored.values, live)
			if len(shared) == 0 {
				continue
			}
			columns := slices.Sorted(maps.Keys(stored.values))
			signature := strings.Join(columns, "\x1f")
			if _, ok := indexes[signature]; !ok {
				idx, err := indexShared(live, columns, func(row map[string]interface{}) (map[string]interface{}, error) { return row, nil })
				if err != nil {
					return absorbed, err
				}
				indexes[signature] = append(indexes[signature], idx)
				if rounded != nil {
					if idx, err = indexShared(live, columns, rounded.form); err != nil {
						return absorbed, err
					}
					indexes[signature] = append(indexes[signature], idx)
				}
			}
			for _, idx := range indexes[signature] {
				if l, how := idx.take(stored, shared); l != nil {
					found[i].live = l
					absorbed.count(how)
					break
				}
			}
		}
		if err := handle(found); err != nil {
			return absorbed, err
		}
	}
	return absorbed, nil
}

// sharedColumns lists the columns a copied row has in common with the table, or nil when it has
// exactly the table's columns (then the row is simply not there any more).
func sharedColumns(values map[string]string, live []*liveRow) []string {
	if len(live) == 0 {
		return nil
	}
	now := live[0].row
	var out []string
	for c := range now {
		if _, ok := values[c]; ok {
			out = append(out, c)
		}
	}
	if len(out) == len(now) && len(out) == len(values) {
		return nil
	}
	slices.Sort(out)
	return out
}

func rowValues(rowDataJSON string) map[string]interface{} {
	values := map[string]interface{}{}
	_ = json.Unmarshal([]byte(rowDataJSON), &values)
	return values
}

func rowJSON(row map[string]interface{}) string {
	data, _ := json.Marshal(common.NormalizeRow(row)) // a map of strings always works
	return string(data)
}

// inPortions repeats a step that handles up to copyPortion rows until nothing is left.
func inPortions(step func(limit int) (int64, error)) error {
	for {
		if n, err := step(copyPortion); err != nil || n < int64(copyPortion) {
			return err
		}
	}
}

// snapshotTableNoPK compares the whole table with its copy: without a primary key there is nothing
// to page by, and a row's content is its identity, so a changed row reads as one DELETE and one
// INSERT. Only what differs is written.
func (svc *Service) snapshotTableNoPK(ctx context.Context, adapter adapters.DBAdapter, dbCfg *store.MonitoredDatabase, mapping store.TableMapping) (result SnapshotResult) {
	databaseID, table := dbCfg.ID, mapping.RawTableName
	result = SnapshotResult{TableName: table}

	previous, err := svc.store.GetLatestSnapshot(ctx, databaseID, table)
	if err != nil {
		result.Error = err
		return result
	}
	rows, err := adapter.FetchTableRows(ctx, table)
	if err != nil {
		svc.telemetry.Emit(ctx, "SNAPSHOT_FAILED", "adapters."+dbCfg.EngineType, telemetry.Error, &databaseID, err.Error(), map[string]interface{}{"table": table})
		result.Error = err
		return result
	}
	svc.stillReading(databaseID)
	result.RowCount = len(rows)
	live := liveRows(rows, mapping.IgnoredColumns)
	hashes := make([]string, len(live))
	for i, l := range live {
		hashes[i] = l.hash
	}
	tableHash := common.TableHashFromRowHashes(hashes)

	mark := store.CopyUnfinished
	snapshotID := ""
	if previous != nil {
		snapshotID = previous.ID
	}
	switch {
	case previous == nil:
		mark, snapshotID, result.FirstEver = store.CopyFirst, store.NewID(), true
		err = svc.store.CreateSnapshot(ctx, snapshotID, databaseID, table, mark, nil, nil)
	case previous.ChecksumHash == store.CopyFirst: // it was never finished: start again
		mark, result.FirstEver = store.CopyFirst, true
		err = inPortions(func(limit int) (int64, error) { return svc.store.DropCopy(ctx, snapshotID, limit) })
	default:
		err = svc.adoptKeyedRows(ctx, previous)
	}
	if err != nil {
		result.Error = err
		return result
	}
	if previous != nil && previous.ChecksumHash == tableHash {
		result.Unchanged = true
		result.Error = svc.store.FinishCopy(ctx, snapshotID, tableHash)
		return result
	}

	rec := svc.newRecorder(dbCfg, mapping, snapshotID, nil)
	rec.baseline = result.FirstEver
	defer func() { result.DiffCount = rec.announce(ctx) }()
	save := func(ch store.CopyChanges, diffs []RowDiff) error {
		ch.Events = rec.eventsFor(ctx, diffs)
		if err := svc.store.ApplyCopyChanges(ctx, snapshotID, mark, ch); err != nil {
			return err
		}
		rec.events = append(rec.events, ch.Events...)
		return nil
	}
	if !result.FirstEver {
		var rounded *rounding
		if previous.Legacy {
			rounded = roundingOf(ctx, adapter, table)
		}
		result.tally, err = svc.matchCopy(ctx, snapshotID, rounded, live, false, func(found []copyMatch) error {
			var ch store.CopyChanges
			var diffs []RowDiff
			for _, m := range found {
				if m.live != nil {
					ch.Replace = append(ch.Replace, store.CopyRow{ID: m.copy.ID, RowHash: m.live.hash, RowDataJSON: rowJSON(m.live.row)})
					continue
				}
				ch.Remove = append(ch.Remove, m.copy.ID)
				diffs = append(diffs, RowDiff{RowKey: m.copy.RowKey, ChangeType: "DELETE", OldValuesJSON: m.copy.RowDataJSON})
			}
			return save(ch, diffs)
		})
		if err != nil {
			result.Error = err
			return result
		}
	}
	added := slices.DeleteFunc(live, func(l *liveRow) bool { return l.matched })
	// In the order of the store's index, or every portion would touch all of it.
	slices.SortFunc(added, func(a, b *liveRow) int { return strings.Compare(a.hash, b.hash) })
	for portion := range slices.Chunk(added, copyPortion) {
		ch := store.CopyChanges{Add: make([]store.SnapshotRow, len(portion))}
		diffs := make([]RowDiff, len(portion))
		for i, l := range portion {
			data := rowJSON(l.row)
			ch.Add[i] = store.SnapshotRow{RowHash: l.hash, RowDataJSON: data}
			diffs[i] = RowDiff{RowKey: common.RowKey(nil, l.row), ChangeType: "INSERT", NewValuesJSON: data}
		}
		if err := save(ch, diffs); err != nil {
			result.Error = err
			return result
		}
	}
	result.Error = svc.store.FinishCopy(ctx, snapshotID, tableHash)
	result.Unchanged = !result.FirstEver && len(rec.events) == 0
	return result
}

// adoptKeyedRows moves the rows of a table that lost its primary key into the copy.
func (svc *Service) adoptKeyedRows(ctx context.Context, previous *store.Snapshot) error {
	known, err := svc.store.HasRowStates(ctx, previous.DatabaseID, previous.TableName)
	if err != nil || !known {
		return err
	}
	hasCopy, err := svc.store.HasCopyRows(ctx, previous.ID)
	if err != nil {
		return err
	}
	if previous.ChecksumHash != store.CopyUnfinished && (hasCopy || previous.ChecksumHash == common.TableHash(nil)) {
		// Left over from a key the table had long ago: the copy is newer.
		return inPortions(func(limit int) (int64, error) {
			return svc.store.DropRowStates(ctx, previous.DatabaseID, previous.TableName, limit)
		})
	}
	previous.ChecksumHash = store.CopyUnfinished
	return inPortions(func(limit int) (int64, error) {
		return svc.store.MoveStatesToCopy(ctx, previous.DatabaseID, previous.TableName, previous.ID, limit)
	})
}

// adoptCopy moves the copy of a table that gained a primary key into the by-key store. Each copied
// row gets the key of the same row in the table now; one that is not there any more is reported as
// deleted. The full pass that has to follow (fullPass) finds the rest: rows that are new, and rows
// that kept their key and changed. If this breaks off, the next scan goes on with what is left.
func (svc *Service) adoptCopy(ctx context.Context, adapter adapters.DBAdapter, dbCfg *store.MonitoredDatabase, mapping store.TableMapping, pkColumns []string, previous *store.Snapshot) (fullPass bool, reported int, err error) {
	databaseID, table := dbCfg.ID, mapping.RawTableName
	unfinished := previous.ChecksumHash == store.CopyUnfinished
	hasCopy, err := svc.store.HasCopyRows(ctx, previous.ID)
	if err != nil || !hasCopy {
		return unfinished, 0, err
	}
	known, err := svc.store.HasRowStates(ctx, databaseID, table)
	if err != nil {
		return false, 0, err
	}
	if known && !unfinished {
		same, err := svc.store.HasRowStatesOf(ctx, databaseID, table, previous.ID)
		if err != nil || same {
			return false, 0, err // an old version kept the rows in both places
		}
		// Left over from a key the table had long ago: the copy is newer.
		if err := inPortions(func(limit int) (int64, error) { return svc.store.DropRowStates(ctx, databaseID, table, limit) }); err != nil {
			return false, 0, err
		}
		known = false
	}

	rows, err := adapter.FetchTableRows(ctx, table)
	if err != nil {
		return false, 0, err
	}
	svc.stillReading(databaseID)
	live := liveRows(rows, mapping.IgnoredColumns)
	used := map[string]bool{} // keys that have a row in the by-key store
	if known {
		for portion := range slices.Chunk(live, copyPortion) {
			keys := make([]string, len(portion))
			for i, l := range portion {
				keys[i] = common.RowKey(pkColumns, l.row)
			}
			states, err := svc.store.GetRowStatesByKeys(ctx, databaseID, table, keys)
			if err != nil {
				return false, 0, err
			}
			for i, l := range portion {
				if _, ok := states[keys[i]]; ok {
					l.matched, used[keys[i]] = true, true
				}
			}
		}
	}
	if err := svc.store.MarkCopy(ctx, previous.ID, store.CopyUnfinished); err != nil {
		return false, 0, err
	}

	rec := svc.newRecorder(dbCfg, mapping, previous.ID, nil)
	rec.baseline = false
	defer func() { reported = rec.announce(ctx) }()
	carried := 0
	var rounded *rounding
	if previous.Legacy {
		rounded = roundingOf(ctx, adapter, table)
	}
	absorbed, err := svc.matchCopy(ctx, previous.ID, rounded, live, true, func(found []copyMatch) error {
		var ch store.RowChanges
		var diffs []RowDiff
		for _, m := range found {
			ch.TakenFromCopy = append(ch.TakenFromCopy, m.copy.ID)
			state := store.RowState{DatabaseID: databaseID, TableName: table, LastSeenSnapshotID: previous.ID}
			if m.live != nil {
				state.RowKey, state.RowHash, state.RowDataJSON = common.RowKey(pkColumns, m.live.row), m.live.hash, rowJSON(m.live.row)
				carried++
			} else if key, ok := keyFrom(m.copy.RowDataJSON, pkColumns); ok && !used[key] {
				// It changed or is gone, but its key is known: the full pass reports which.
				state.RowKey, state.RowHash, state.RowDataJSON = key, m.copy.RowHash, m.copy.RowDataJSON
			} else {
				diffs = append(diffs, RowDiff{RowKey: m.copy.RowKey, ChangeType: "DELETE", OldValuesJSON: m.copy.RowDataJSON})
				continue
			}
			used[state.RowKey] = true
			ch.Rows = append(ch.Rows, state)
		}
		return rec.write(ctx, ch, diffs)
	})
	if err != nil {
		return false, 0, err
	}
	svc.reportUnsure(ctx, databaseID, table, absorbed.Unsure)
	svc.telemetry.Emit(ctx, "TABLE_GAINED_KEY", "diffengine", telemetry.Info, &databaseID,
		fmt.Sprintf("%s has a primary key now, so its rows are recognised by it from here on. %d row(s) were found again by their content. A row that also changed since the last scan is shown as one deleted and one new row.", table, carried),
		map[string]interface{}{"table": table, "rows": carried})
	return true, 0, nil
}

// keyFrom is the key of a stored row, if it has all the columns of the key.
func keyFrom(rowDataJSON string, pkColumns []string) (string, bool) {
	values := rowValues(rowDataJSON)
	for _, c := range pkColumns {
		if _, ok := values[c]; !ok {
			return "", false
		}
	}
	return common.RowKey(pkColumns, values), true
}
