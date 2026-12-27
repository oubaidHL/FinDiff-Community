// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"fmt"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// A table is read in pages, each after the last key of the one before. Should a database sort a kind
// of key by another rule than it compares it, rows are skipped without any error, and a skipped row
// looks like a deleted one. So the rows read are counted against the rows of the table.
//
// The numbers alone cannot tell a skipped row from one that was deleted or added while the scan was
// running. When they do not add up, the table is therefore read once more with a single query, which
// needs no key: the rows that were not seen are taken in, and only rows that this query did not
// give either count as deleted. If it fails, the scan fails and nothing is reported as deleted.
//
// The price is one or two COUNT(*). It reads the smallest index (or the checksum, which reads the
// table anyway, has it already), so it is always cheaper than the whole read it checks. The number
// of rows in the statistics of a database costs nothing, but it is a guess and would not do.
type wholeRead struct {
	svc        *Service
	source     adapters.WholeReader // nil in tests that do not need it
	databaseID string
	mapping    store.TableMapping
	snapshotID string
	before     int64
}

func (svc *Service) newWholeRead(ctx context.Context, adapter adapters.DBAdapter, databaseID string, mapping store.TableMapping, snapshotID string, counted *int64) (*wholeRead, error) {
	w := &wholeRead{svc: svc, databaseID: databaseID, mapping: mapping, snapshotID: snapshotID}
	var ok bool
	if w.source, ok = adapter.(adapters.WholeReader); !ok {
		return w, nil
	}
	if counted != nil {
		w.before = *counted
		return w, nil
	}
	var err error
	w.before, err = w.source.CountRows(ctx, mapping.RawTableName)
	return w, err
}

// goesInCircles is true when far more rows were read than there are: pages come again and again.
func (w *wholeRead) goesInCircles(read int) bool {
	return w.source != nil && int64(read) > 2*w.before+int64(2*scanPageSize)
}

// complete makes sure that every row of the table was seen by this scan, and returns how many were.
// take stores rows that were not. noPages says that the table could not be read in pages at all.
func (w *wholeRead) complete(ctx context.Context, noPages bool, read int, take func([]map[string]interface{}) error, keyOf func(map[string]interface{}) string) (int, error) {
	if w.source == nil {
		return read, nil
	}
	table, st := w.mapping.RawTableName, w.svc.store
	after, err := w.source.CountRows(ctx, table)
	if err != nil {
		return read, err
	}
	seen, err := st.CountRowStatesOf(ctx, w.databaseID, table, w.snapshotID)
	if err != nil {
		return read, err
	}
	if !noPages && seen >= min(w.before, after) {
		return read, nil
	}

	var skipped, known int64 // known ones were in the copy, so they are not new
	err = w.source.EachRow(ctx, table, scanPageSize, func(rows []map[string]interface{}) error {
		w.svc.stillReading(w.databaseID)
		keys := make([]string, len(rows))
		for i, r := range rows {
			keys[i] = keyOf(r)
		}
		states, err := st.GetRowStatesByKeys(ctx, w.databaseID, table, keys)
		if err != nil {
			return err
		}
		var unread []map[string]interface{}
		for i, r := range rows {
			s, ok := states[keys[i]]
			if ok && s.LastSeenSnapshotID == w.snapshotID {
				continue
			}
			if ok {
				known++
			}
			unread = append(unread, r)
		}
		skipped += int64(len(unread))
		if len(unread) == 0 {
			return nil
		}
		return take(unread)
	})
	if err != nil {
		return read, fmt.Errorf("%d of the %d rows of this table were read, and reading the others failed, so nothing is reported as deleted: %w", seen, min(w.before, after), err)
	}
	if !noPages && w.isFault(ctx, seen, after, skipped, known) {
		w.svc.telemetry.Emit(ctx, "ROWS_SKIPPED_BY_PAGES", "diffengine", telemetry.Warn, &w.databaseID,
			fmt.Sprintf("%s: reading this table page by page gave only %d of its %d rows. FinDiff read it once more in one go and found the other %d, so no change is missing and none is invented, but the scan takes longer. This is normal when rows are deleted and put back while a scan is running. If it comes at every scan of a table that nobody changes, please report it with the types of the key columns.", table, seen, after, skipped),
			map[string]interface{}{"table": table, "read": seen, "rows": after, "found": skipped})
	}
	return int(seen + skipped), nil
}

// isFault tells skipped rows from rows that were added while the scan was running: they were known
// before, or the table is quiet and exactly these rows were missing. Known rows that were deleted and
// put back during the scan look the same, so the message does not say that something is wrong.
func (w *wholeRead) isFault(ctx context.Context, seen, after, skipped, known int64) bool {
	if known > 0 {
		return true
	}
	if skipped == 0 || w.before != after || seen+skipped != after {
		return false
	}
	now, err := w.source.CountRows(ctx, w.mapping.RawTableName)
	return err == nil && now == after
}
