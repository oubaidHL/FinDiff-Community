// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// dueTables keeps the tables whose own interval (or the database's, when they have none) has
// elapsed since their last scan. When no table has its own interval the database job already
// runs at the right pace, so everything is due.
func dueTables(mappings []store.TableMapping, databaseInterval int, lastScans map[string]time.Time, now time.Time) []store.TableMapping {
	custom := false
	for _, m := range mappings {
		custom = custom || m.SnapshotIntervalSeconds != nil
	}
	if !custom {
		return mappings
	}
	var due []store.TableMapping
	for _, m := range mappings {
		seconds := databaseInterval
		if m.SnapshotIntervalSeconds != nil {
			seconds = *m.SnapshotIntervalSeconds
		}
		interval := time.Duration(max(seconds, 60)) * time.Second
		// The job itself starts a moment late or early: without some slack a table would wait a whole extra tick.
		slack := min(interval/10, 30*time.Second)
		last, scanned := lastScans[m.RawTableName]
		if !scanned || now.Sub(last) >= interval-slack {
			due = append(due, m)
		}
	}
	return due
}

// ignoredColumns lists the columns switched off in Schema Manager. Primary-key columns always
// count, because they are what identifies a row.
func (svc *Service) ignoredColumns(ctx context.Context, tableMappingID string, pkColumns []string) (map[string]bool, error) {
	cols, err := svc.store.ListColumnMappings(ctx, tableMappingID)
	if err != nil {
		return nil, err
	}
	ignored := map[string]bool{}
	for _, c := range cols {
		if !c.IsMonitored {
			ignored[c.RawColumnName] = true
		}
	}
	for _, c := range pkColumns {
		delete(ignored, c)
	}
	return ignored, nil
}

// withoutColumns returns the row without the ignored columns, leaving the original untouched
// (its key and watermark are still needed). Dropping them before hashing means a column switched
// off or on looks like a column dropped or added, which the differ already absorbs quietly.
func withoutColumns(row map[string]interface{}, ignored map[string]bool) map[string]interface{} {
	if len(ignored) == 0 {
		return row
	}
	out := make(map[string]interface{}, len(row))
	for k, v := range row {
		if !ignored[k] {
			out[k] = v
		}
	}
	return out
}

// withoutColumnsJSON does the same for a stored row. FinDiff's copy can still hold a column that was
// switched off after the copy was made (or before 1.1.1 was updated): shown next to a new row
// without it, it would look as if the column had been emptied.
func withoutColumnsJSON(data string, ignored map[string]bool) string {
	if data == "" || len(ignored) == 0 {
		return data
	}
	var row map[string]json.RawMessage
	if err := json.Unmarshal([]byte(data), &row); err != nil {
		return data
	}
	before := len(row)
	for c := range ignored {
		delete(row, c)
	}
	if len(row) == before {
		return data
	}
	out, err := json.Marshal(row)
	if err != nil {
		return data
	}
	return string(out)
}

// settingScannedColumns remembers, per table, which columns the last whole read of it covered.
const settingScannedColumns = "scanned_columns:"

func columnList(columns []string) string {
	sorted := slices.Sorted(slices.Values(columns))
	b, _ := json.Marshal(sorted)
	return string(b)
}

// columnsChanged reports whether the columns that count are others than at the last whole read of
// the table: one was added, dropped, or switched on or off.
func (svc *Service) columnsChanged(ctx context.Context, tableMappingID string, columns []string) (bool, error) {
	last, _, err := svc.store.GetSetting(ctx, settingScannedColumns+tableMappingID)
	return last != columnList(columns), err
}

func (svc *Service) rememberColumns(ctx context.Context, tableMappingID string, columns []string) error {
	return svc.store.SetSetting(ctx, settingScannedColumns+tableMappingID, columnList(columns))
}

// resumePosition returns where the table stands right now in the terms of its incremental strategy:
// the newest watermark or SCN, or the change feed's current version. Read it before reading rows,
// and it is a safe cursor for the next run. When it cannot be read, a watermark or SCN keeps its old
// position (rows are then read twice, which is harmless) and a feed gets none, which makes the next
// run a full scan.
func (svc *Service) resumePosition(ctx context.Context, adapter adapters.DBAdapter, mapping store.TableMapping, databaseID string) string {
	var err error
	switch mapping.ScanStrategy {
	case "watermark", "oracle_scn":
		column := mapping.WatermarkColumn
		if mapping.ScanStrategy == "oracle_scn" {
			column = "ORA_ROWSCN"
		}
		reader, ok := adapter.(adapters.MaxValueReader)
		if !ok || column == "" {
			return mapping.IncrementalCursor
		}
		var v interface{}
		if v, err = reader.MaxValue(ctx, mapping.RawTableName, column); err == nil {
			if v == nil {
				return "" // empty table
			}
			return common.CursorText(v)
		}
	case "mssql_change_tracking", "pg_logical", "mysql_binlog":
		ct, ok := adapter.(adapters.ChangeTrackingSupport)
		if !ok {
			return ""
		}
		if supported, _ := ct.SupportsChangeTracking(ctx, mapping.RawTableName); !supported {
			return ""
		}
		var version int64
		if version, err = ct.CurrentChangeVersion(ctx); err == nil {
			return strconv.FormatInt(version, 10)
		}
	}
	if err != nil {
		svc.telemetry.Emit(ctx, "SCAN_POSITION_UNKNOWN", "diffengine", telemetry.Warn, &databaseID,
			"could not read where to resume "+mapping.RawTableName+" from, so the next run may read more than it needs: "+err.Error(),
			map[string]interface{}{"table": mapping.RawTableName})
	}
	if mapping.ScanStrategy == "watermark" || mapping.ScanStrategy == "oracle_scn" {
		return mapping.IncrementalCursor
	}
	return ""
}
