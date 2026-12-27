// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// Up to version 1.1.1 FinDiff's copy of a table could differ from the table in two ways. The
// functions here keep the first scan after the upgrade from reporting that as changes.

// rounding knows how 1.1.1 read the MySQL FLOAT values of a table: rounded to six digits (1234567 as
// 1234570), except for columns with a fixed number of decimals.
type rounding struct {
	columns func() ([]string, error) // asked only when a row needs it
	names   []string
	asked   bool
}

// roundingOf returns nil for the engines whose values were always read exactly.
func roundingOf(ctx context.Context, adapter any, table string) *rounding {
	a, ok := adapter.(interface {
		RoundedColumns(ctx context.Context, table string) ([]string, error)
	})
	if !ok {
		return nil
	}
	return &rounding{columns: func() ([]string, error) { return a.RoundedColumns(ctx, table) }}
}

// form is the row as 1.1.1 would have read it, or nil when that is the same.
func (r *rounding) form(row map[string]interface{}) (map[string]interface{}, error) {
	if !r.asked {
		names, err := r.columns()
		if err != nil {
			return nil, err
		}
		r.names, r.asked = names, true
	}
	var out map[string]interface{}
	for _, c := range r.names {
		f, ok := row[c].(float32)
		if !ok {
			continue
		}
		// The same steps as MySQL (six digits as text) and its driver (text to float32).
		old, err := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', 6, 64), 32)
		if err != nil || float32(old) == f {
			continue
		}
		if out == nil {
			out = maps.Clone(row)
		}
		out[c] = float32(old)
	}
	return out, nil
}

// index finds the rows of a table by the hash of their old form.
func (r *rounding) index(live []*liveRow, hash func(map[string]interface{}) string) (liveIndex, error) {
	var failed error
	idx := indexLive(live, func(l *liveRow) string {
		old, err := r.form(l.row)
		if err != nil {
			failed = err
		}
		if old == nil {
			return ""
		}
		return hash(old)
	})
	return idx, failed
}

// acceptRounded marks the known state of a row as unchanged when 1.1.1 stored it and it is exactly
// the row read now, rounded. Anything else stays a change. live are the same rows as page.
func acceptRounded(r *rounding, live []*liveRow, page []store.SnapshotRow, known map[string]store.RowState, key []string) (absorbed tally, err error) {
	if r == nil {
		return absorbed, nil
	}
	for i, row := range page {
		prev, ok := known[row.RowKey]
		if !ok || !prev.Legacy || prev.RowHash == row.RowHash {
			continue
		}
		old, err := r.form(live[i].row)
		if err != nil {
			return absorbed, err
		}
		if old == nil {
			continue
		}
		if common.RowHash(old) != prev.RowHash {
			how := compareStored(prev, old, live[i].whole, key)
			if how == different {
				continue
			}
			absorbed.count(how)
		}
		prev.RowHash = row.RowHash
		known[row.RowKey] = prev
	}
	return absorbed, nil
}

// dropRoundedKeys forgets the copy of a table whose key has a FLOAT that 1.1.1 kept rounded, and
// reports whether it did. The rows of such a copy cannot be found again: their keys are others now,
// and several rows had become one. The scan then learns the table anew.
func (svc *Service) dropRoundedKeys(ctx context.Context, adapter any, mapping store.TableMapping, pkColumns []string, previous *store.Snapshot) (bool, error) {
	r := roundingOf(ctx, adapter, mapping.RawTableName)
	if r == nil || !previous.Legacy {
		return false, nil
	}
	names, err := r.columns()
	if err != nil || !slices.ContainsFunc(pkColumns, func(c string) bool { return slices.Contains(names, c) }) {
		return false, err
	}
	databaseID, table := mapping.DatabaseID, mapping.RawTableName
	known, err := svc.store.HasRowStates(ctx, databaseID, table)
	if err != nil {
		return false, err
	}
	if !known {
		// It was empty, or it had no key until now (adoptCopy finds its rows by their content), or
		// FinDiff was stopped right after forgetting the copy.
		hasCopy, err := svc.store.HasCopyRows(ctx, previous.ID)
		if err != nil || hasCopy || previous.ChecksumHash == common.TableHash(nil) {
			return false, err
		}
	}
	svc.telemetry.Emit(ctx, "TABLE_COPY_RENEWED", "diffengine", telemetry.Warn, &databaseID,
		fmt.Sprintf("%s: the key of this table has a FLOAT column, and an earlier version of FinDiff kept such keys rounded. FinDiff now makes a new copy of the table. Changes since the last scan of the earlier version are not in the history. From now on every change is reported.", table),
		map[string]interface{}{"table": table})
	return true, inPortions(func(limit int) (int64, error) { return svc.store.DropRowStates(ctx, databaseID, table, limit) })
}

// partlyReadKeys are the kinds of key columns with which 1.1.1 could not find the next page: it
// skipped rows or stopped early, and nothing told anybody. (Found by running the test of every kind
// of key, keys_test.go in internal/adapters, on 1.1.1.)
var partlyReadKeys = map[string][]string{
	"mssql":   {"decimal", "numeric", "money", "smallmoney", "time", "datetime", "char", "varchar", "sql_variant"},
	"mysql":   {"enum", "set"},
	"mariadb": {"enum", "set", "bit"},
	"oracle":  {"date", "timestamp", "binary_float", "binary_double"},
	"sqlite":  {"date", "datetime", "timestamp"},
}

// partlyReadTexts were only read in part when the sessions of the server sort texts by the rules of a
// country, which is no longer to be seen. The number of rows must prove it.
var partlyReadTexts = map[string][]string{"oracle": {"char", "varchar2", "nchar", "nvarchar2"}}

const settingPartlyRead = "partly_read:"

// partCopy is a copy that 1.1.1 did not read to its end. The rows it left out are not new.
type partCopy struct {
	svc        *Service
	mapping    store.TableMapping
	snapshotID string
	// dateAt is for SQLite: 1.1.1 left the rest of a day (the value of this key column) out when a
	// page ended in the middle of it, but never a whole day. -1 when that does not help.
	dateAt    int
	pkColumns []string
	days      map[string]bool // whether some row of the day was known
}

// partlyRead returns nil when 1.1.1 read this table to its end. Otherwise it does so until
// partlyReadDone, also when a scan breaks off.
func (svc *Service) partlyRead(ctx context.Context, engineType string, mapping store.TableMapping, columns []adapters.ColumnMetadata, previous *store.Snapshot) (*partCopy, error) {
	if previous == nil || !previous.Legacy {
		return nil, nil
	}
	copied := &partCopy{svc: svc, mapping: mapping, dateAt: -1, pkColumns: common.PrimaryKeyColumns(columns), days: map[string]bool{}}
	isOne := func(column string, types []string) bool {
		return slices.ContainsFunc(columns, func(c adapters.ColumnMetadata) bool {
			dataType, _, _ := strings.Cut(strings.ToLower(c.DataType), "(")
			return c.ColumnName == column && slices.Contains(types, dataType)
		})
	}
	suspect, suspectText := false, false
	for i, c := range copied.pkColumns {
		suspectText = suspectText || isOne(c, partlyReadTexts[engineType])
		if !isOne(c, partlyReadKeys[engineType]) {
			continue
		}
		if engineType != "sqlite" {
			suspect = true
		} else if i < len(copied.pkColumns)-1 && copied.dateAt < 0 {
			suspect, copied.dateAt = true, i // as the last column it was read well
		}
	}
	if !suspect && !suspectText {
		return nil, nil
	}
	v, _, err := svc.store.GetSetting(ctx, settingPartlyRead+mapping.ID)
	if err != nil {
		return nil, err
	}
	if v != "" {
		return copied, nil
	}
	known, err := svc.store.CountRowStates(ctx, mapping.DatabaseID, mapping.RawTableName)
	if err != nil {
		return nil, err
	}
	counted := previous.FastRowCount != nil
	if known < int64(scanPageSize) || counted && *previous.FastRowCount <= known || !counted && !suspect {
		return nil, nil // one page, or as many rows as the table had
	}
	return copied, svc.store.SetSetting(ctx, settingPartlyRead+mapping.ID, "1")
}

func (svc *Service) partlyReadDone(ctx context.Context, mapping store.TableMapping) error {
	return svc.store.SetSetting(ctx, settingPartlyRead+mapping.ID, "")
}

// look must see every page before it is stored: it finds out which days were known.
func (p *partCopy) look(ctx context.Context, keys []string) error {
	if p == nil || p.dateAt < 0 {
		return nil
	}
	for _, k := range keys {
		day := p.day(k)
		if _, ok := p.days[day]; ok {
			continue
		}
		known, err := p.svc.store.HasRowStatesFrom(ctx, p.mapping.DatabaseID, p.mapping.RawTableName, day, p.snapshotID)
		if err != nil {
			return err
		}
		p.days[day] = known
	}
	return nil
}

// day is the start of a row's key up to the date.
func (p *partCopy) day(key string) string {
	end := 0
	for range p.dateAt + 1 {
		end += strings.IndexByte(key[end:], '\x1f') + 1
	}
	return key[:end]
}

// withoutUnread drops the INSERTs of rows that 1.1.1 left out and returns how many there were.
func (p *partCopy) withoutUnread(diffs []RowDiff) (rest []RowDiff, dropped int) {
	if p == nil {
		return diffs, 0
	}
	for _, d := range diffs {
		if d.ChangeType == "INSERT" && (p.dateAt < 0 || p.days[p.day(d.RowKey)]) {
			dropped++
		} else {
			rest = append(rest, d)
		}
	}
	return rest, dropped
}

func (svc *Service) reportPartlyRead(ctx context.Context, databaseID, table string, rows int) {
	if rows == 0 {
		return
	}
	svc.telemetry.Emit(ctx, "TABLE_COPY_COMPLETED", "diffengine", telemetry.Warn, &databaseID,
		fmt.Sprintf("%s: an earlier version of FinDiff could not read this table to its end. %d row(s) that were missing in its copy were added now. They are not reported as new, although some of them may be. From now on every row is watched.", table, rows),
		map[string]interface{}{"table": table, "rows": rows})
}

// reportNeverRead is for a table of which 1.1.1 stored the first rows and then failed, every time.
func (svc *Service) reportNeverRead(ctx context.Context, databaseID, table string, rows int) {
	svc.telemetry.Emit(ctx, "TABLE_COPY_COMPLETED", "diffengine", telemetry.Warn, &databaseID,
		fmt.Sprintf("%s: an earlier version of FinDiff never read this table to its end, so its changes are not in the history. FinDiff has now made a complete copy of its %d row(s). From now on every change is reported.", table, rows),
		map[string]interface{}{"table": table, "rows": rows})
}
