// SPDX-License-Identifier: AGPL-3.0-only

package importexport

import (
	"context"
	"fmt"
	"sort"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/store"
)

type ApplyResult struct {
	AppliedTables  int
	AppliedColumns int
	Errors         []string
}

// ApplyRows validates every row's table/column name against the live
// metadata scan before writing anything for that row — a renamed or dropped
// column produces an error entry rather than silently corrupting a mapping,
// per the spec's "partial match handling" requirement. Valid rows are still
// applied even when other rows in the same file are rejected.
func ApplyRows(ctx context.Context, s *store.Store, databaseID string, liveTables []adapters.TableMetadata, rows []Row) (ApplyResult, error) {
	liveByTable := adapters.Readable(liveTables)

	current, err := s.ListTableMappings(ctx, databaseID)
	if err != nil {
		return ApplyResult{}, err
	}
	mapped := make(map[string]store.TableMapping, len(current))
	for _, m := range current {
		mapped[m.RawTableName] = m
	}

	result := ApplyResult{}
	usable := make([]Row, 0, len(rows))
	for _, r := range rows {
		if r.Problem != "" {
			name := r.QualifiedTableName()
			if r.ColumnName != "" {
				name += "." + r.ColumnName
			}
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %s — skipped", name, r.Problem))
			continue
		}
		usable = append(usable, r)
	}
	grouped := groupByTable(usable)
	tableKeys := make([]string, 0, len(grouped))
	for k := range grouped {
		tableKeys = append(tableKeys, k)
	}
	sort.Strings(tableKeys)

	for _, tableKey := range tableKeys {
		tableRows := grouped[tableKey]
		liveTable, ok := liveByTable[tableKey]
		if !ok {
			result.Errors = append(result.Errors, fmt.Sprintf("table %q not found in the current schema scan — skipped", tableKey))
			continue
		}

		validColumns := make(map[string]bool, len(liveTable.Columns))
		for _, c := range liveTable.Columns {
			validColumns[c.ColumnName] = true
		}

		var tableRow *Row
		var columnRows []Row
		for i := range tableRows {
			if tableRows[i].IsTableRow() {
				tableRow = &tableRows[i]
			} else {
				columnRows = append(columnRows, tableRows[i])
			}
		}

		// What the file does not say stays as it is: the group always, and everything about the
		// table when the file only has lines for its columns.
		tm, ok := mapped[tableKey]
		if !ok {
			tm = store.TableMapping{DatabaseID: databaseID, RawTableName: tableKey, IsMonitored: true}
		}
		if tableRow != nil {
			if tm.BusinessLabel != tableRow.BusinessLabel || tm.CategoryPosition != tableRow.CategoryPosition || tm.Description != tableRow.Description {
				tm.IsAIGenerated = false
			}
			tm.BusinessLabel = tableRow.BusinessLabel
			tm.CategoryPosition = tableRow.CategoryPosition
			tm.Description = tableRow.Description
			tm.IsMonitored = tableRow.IsMonitored
		}

		tableMappingID, err := s.UpsertTableMapping(ctx, tm)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("table %q: %v", tableKey, err))
			continue
		}
		result.AppliedTables++

		for _, colRow := range columnRows {
			if !validColumns[colRow.ColumnName] {
				result.Errors = append(result.Errors, fmt.Sprintf("table %q: column %q not found in the current schema scan — skipped", tableKey, colRow.ColumnName))
				continue
			}
			_, err := s.UpsertColumnMapping(ctx, store.ColumnMapping{
				TableMappingID: tableMappingID,
				RawColumnName:  colRow.ColumnName,
				BusinessLabel:  colRow.BusinessLabel,
				IsMonitored:    colRow.IsMonitored,
			})
			if err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("table %q column %q: %v", tableKey, colRow.ColumnName, err))
				continue
			}
			result.AppliedColumns++
		}
	}

	return result, nil
}

func groupByTable(rows []Row) map[string][]Row {
	grouped := map[string][]Row{}
	for _, r := range rows {
		key := r.QualifiedTableName()
		grouped[key] = append(grouped[key], r)
	}
	return grouped
}
