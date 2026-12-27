// SPDX-License-Identifier: AGPL-3.0-only

package importexport

import (
	"fmt"
	"io"
	"strings"

	"github.com/xuri/excelize/v2"
)

const sheetName = "Mapping"

func WriteXLSX(w io.Writer, rows []Row) error {
	f := excelize.NewFile()
	defer f.Close()

	if err := f.SetSheetName("Sheet1", sheetName); err != nil {
		return fmt.Errorf("naming sheet: %w", err)
	}

	for col, header := range Header {
		cell, _ := excelize.CoordinatesToCellName(col+1, 1)
		if err := f.SetCellValue(sheetName, cell, header); err != nil {
			return fmt.Errorf("writing header: %w", err)
		}
	}

	for i, row := range rows {
		excelRow := i + 2
		values := []interface{}{row.SchemaName, row.TableName, row.ColumnName, row.BusinessLabel, row.CategoryPosition, row.Description, row.IsMonitored}
		for col, v := range values {
			cell, _ := excelize.CoordinatesToCellName(col+1, excelRow)
			if err := f.SetCellValue(sheetName, cell, v); err != nil {
				return fmt.Errorf("writing row %d: %w", excelRow, err)
			}
		}
	}

	if err := f.Write(w); err != nil {
		return fmt.Errorf("writing xlsx: %w", err)
	}
	return nil
}

func ReadXLSX(r io.Reader) ([]Row, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, fmt.Errorf("opening xlsx: %w", err)
	}
	defer f.Close()

	sheet := f.GetSheetName(0)
	sheetRows, err := f.GetRows(sheet)
	if err != nil {
		return nil, fmt.Errorf("reading sheet %q: %w", sheet, err)
	}
	if len(sheetRows) == 0 {
		return nil, nil
	}

	var rows []Row
	for _, cells := range sheetRows[1:] { // skip header
		if isBlankRow(cells) {
			continue
		}
		rows = append(rows, rowFromCells(cells))
	}
	return rows, nil
}

func isBlankRow(cells []string) bool {
	for _, c := range cells {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func cellAt(cells []string, i int) string {
	if i >= len(cells) {
		return ""
	}
	return strings.TrimSpace(cells[i])
}

func rowFromCells(cells []string) Row {
	isMonitored, problem := true, ""
	switch v := strings.ToLower(cellAt(cells, 6)); v {
	case "", "true", "t", "1", "yes", "y", "x", "vrai", "oui", "o":
	case "false", "f", "0", "no", "n", "faux", "non":
		isMonitored = false
	default:
		problem = fmt.Sprintf("is_monitored is %q, use true or false", v)
	}

	return Row{
		SchemaName:       cellAt(cells, 0),
		TableName:        cellAt(cells, 1),
		ColumnName:       cellAt(cells, 2),
		BusinessLabel:    cellAt(cells, 3),
		CategoryPosition: cellAt(cells, 4),
		Description:      cellAt(cells, 5),
		IsMonitored:      isMonitored,
		Problem:          problem,
	}
}
