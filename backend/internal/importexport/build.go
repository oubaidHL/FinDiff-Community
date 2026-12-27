// SPDX-License-Identifier: AGPL-3.0-only

package importexport

import (
	"sort"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/store"
)

// BuildRows produces one table-level row plus one row per column for every
// table in the live metadata scan, pre-filling business_label/category/
// description/is_monitored from any existing mapping so re-exporting after
// partial mapping doesn't lose work already done in the UI.
func BuildRows(tables []adapters.TableMetadata, tableMappings []store.TableMapping, columnMappingsByTableID map[string][]store.ColumnMapping) []Row {
	tableMappingByName := make(map[string]store.TableMapping, len(tableMappings))
	for _, tm := range tableMappings {
		tableMappingByName[tm.RawTableName] = tm
	}

	sorted := make([]adapters.TableMetadata, len(tables))
	copy(sorted, tables)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].QualifiedName() < sorted[j].QualifiedName() })

	var rows []Row
	for _, table := range sorted {
		qname := table.QualifiedName()
		tm, hasMapping := tableMappingByName[qname]

		rows = append(rows, Row{
			SchemaName:       table.SchemaName,
			TableName:        table.TableName,
			BusinessLabel:    tm.BusinessLabel,
			CategoryPosition: tm.CategoryPosition,
			Description:      tm.Description,
			IsMonitored:      !hasMapping || tm.IsMonitored,
		})

		colMapByName := map[string]store.ColumnMapping{}
		if hasMapping {
			for _, cm := range columnMappingsByTableID[tm.ID] {
				colMapByName[cm.RawColumnName] = cm
			}
		}

		cols := make([]adapters.ColumnMetadata, len(table.Columns))
		copy(cols, table.Columns)
		sort.Slice(cols, func(i, j int) bool { return cols[i].ColumnName < cols[j].ColumnName })

		for _, col := range cols {
			cm, hasCol := colMapByName[col.ColumnName]
			rows = append(rows, Row{
				SchemaName:    table.SchemaName,
				TableName:     table.TableName,
				ColumnName:    col.ColumnName,
				BusinessLabel: cm.BusinessLabel,
				IsMonitored:   !hasCol || cm.IsMonitored,
			})
		}
	}

	return rows
}
