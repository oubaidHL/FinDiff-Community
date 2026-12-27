// SPDX-License-Identifier: AGPL-3.0-only

// Package report generates human-readable compliance artifacts from
// FinDiff's own diff history — the auditor-ready counterpart to
// internal/retention's raw CSV/JSON export.
package report

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"

	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
)

type ComplianceReportParams struct {
	DatabaseID string
	From       time.Time
	To         time.Time
}

var columnWidths = []float64{28, 20, 45, 20, 35, 42}

// GenerateComplianceReport renders every diff_event for (DatabaseID, From,
// To) into a PDF: a summary of change counts (including expected vs.
// unexpected, per internal/store.ExpectedChange) followed by one row per
// change — something to hand an auditor, not a CSV to reformat themselves.
func GenerateComplianceReport(ctx context.Context, s *store.Store, params ComplianceReportParams) ([]byte, error) {
	dbCfg, err := s.GetMonitoredDatabase(ctx, params.DatabaseID)
	if err != nil {
		return nil, err
	}
	if dbCfg == nil {
		return nil, fmt.Errorf("monitored database %s not found", params.DatabaseID)
	}

	events, err := s.ListDiffEvents(ctx, store.DiffEventFilter{
		DatabaseID: params.DatabaseID,
		From:       &params.From,
		To:         &params.To,
	})
	if err != nil {
		return nil, err
	}

	mappings, err := s.ListTableMappings(ctx, params.DatabaseID)
	if err != nil {
		return nil, err
	}
	labels := make(map[string]string, len(mappings))
	for _, m := range mappings {
		if m.BusinessLabel != "" {
			labels[m.RawTableName] = m.BusinessLabel
		}
	}

	var inserts, updates, deletes, expected int
	for _, e := range events {
		switch e.ChangeType {
		case "INSERT":
			inserts++
		case "UPDATE":
			updates++
		case "DELETE":
			deletes++
		}
		if e.Expected {
			expected++
		}
	}

	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetTitle(fmt.Sprintf("FinDiff Compliance Report - %s", dbCfg.Name), true)
	latin := pdf.UnicodeTranslatorFromDescriptor("") // the built-in fonts are Windows-1252, not UTF-8
	pdf.SetAutoPageBreak(true, 15)
	pdf.AddPage()

	pdf.SetFont("Helvetica", "B", 18)
	pdf.CellFormat(0, 10, "FinDiff Compliance Report", "", 1, "L", false, 0, "")

	pdf.SetFont("Helvetica", "", 11)
	pdf.CellFormat(0, 7, latin(fmt.Sprintf("Database: %s (%s)", dbCfg.Name, dbCfg.EngineType)), "", 1, "L", false, 0, "")
	pdf.CellFormat(0, 7, fmt.Sprintf("Period: %s to %s (UTC)", params.From.UTC().Format("2006-01-02 15:04"), params.To.UTC().Format("2006-01-02 15:04")), "", 1, "L", false, 0, "")
	pdf.CellFormat(0, 7, fmt.Sprintf("Generated: %s (UTC)", time.Now().UTC().Format("2006-01-02 15:04")), "", 1, "L", false, 0, "")
	pdf.Ln(4)

	pdf.SetFont("Helvetica", "B", 13)
	pdf.CellFormat(0, 8, "Summary", "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 11)
	pdf.CellFormat(0, 6, fmt.Sprintf("Total changes: %d (Insert: %d, Update: %d, Delete: %d)", len(events), inserts, updates, deletes), "", 1, "L", false, 0, "")
	pdf.CellFormat(0, 6, fmt.Sprintf("Expected: %d   Unexpected: %d", expected, len(events)-expected), "", 1, "L", false, 0, "")
	pdf.Ln(4)

	pdf.SetFont("Helvetica", "B", 13)
	pdf.CellFormat(0, 8, "Change Log", "", 1, "L", false, 0, "")

	drawTableHeader(pdf)
	pdf.SetFont("Helvetica", "", 8)
	rowsSinceHeader := 0
	for _, e := range events {
		if rowsSinceHeader > 0 && rowsSinceHeader%40 == 0 {
			pdf.AddPage()
			drawTableHeader(pdf)
			pdf.SetFont("Helvetica", "", 8)
		}
		expectedStr := "No"
		if e.Expected {
			expectedStr = "Yes"
		}
		row := []string{
			e.DetectedAt.UTC().Format("2006-01-02 15:04"),
			e.ChangeType,
			truncate(e.TableName, 30),
			expectedStr,
			truncate(labels[e.TableName], 22),
			truncate(formatRowKey(e.RowPrimaryKey), 28),
		}
		for i, v := range row {
			pdf.CellFormat(columnWidths[i], 5, latin(v), "1", 0, "L", false, 0, "")
		}
		pdf.Ln(-1)
		rowsSinceHeader++
	}
	if len(events) == 0 {
		pdf.SetFont("Helvetica", "I", 10)
		pdf.CellFormat(0, 8, "No changes were detected in this period.", "", 1, "L", false, 0, "")
	}

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("rendering compliance report PDF: %w", err)
	}
	return buf.Bytes(), nil
}

func drawTableHeader(pdf *fpdf.Fpdf) {
	pdf.SetFont("Helvetica", "B", 9)
	headers := []string{"Date (UTC)", "Type", "Table", "Expected", "Business label", "Row key"}
	for i, h := range headers {
		pdf.CellFormat(columnWidths[i], 6, h, "1", 0, "L", false, 0, "")
	}
	pdf.Ln(-1)
}

// formatRowKey turns the internal "pk:val1\x1fval2\x1f" storage format
// (see adapters/common.BuildRowKey) into a readable "val1, val2" for
// display — the unit-separator delimiter has no business showing up in a
// PDF cell as a raw control character.
func formatRowKey(key string) string {
	key = strings.TrimPrefix(common.ShowNull(key), "pk:")
	key = strings.TrimPrefix(key, "nopk:")
	parts := strings.Split(key, "\x1f")
	var nonEmpty []string
	for _, p := range parts {
		if p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	return strings.Join(nonEmpty, ", ")
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 3 {
		return string(r[:n])
	}
	return string(r[:n-3]) + "..."
}
