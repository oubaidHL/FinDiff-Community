// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
)

const (
	exportPageSize = 1000
	// exportMaxRows bounds one download; a filtered export beyond this should
	// narrow the date range rather than stream the whole history.
	exportMaxRows = 100_000
)

func csvSafe(s string) string { return common.CSVSafe(s) }

// handleExportDiffEvents streams the diff timeline as CSV, applying the same
// filters as the list endpoint. It pages through the store so memory stays
// bounded regardless of how many events match.
func (s *Server) handleExportDiffEvents(w http.ResponseWriter, r *http.Request) {
	filter := diffEventFilterFromRequest(r)
	filter.Limit = exportPageSize
	if filter.To == nil {
		// a change recorded during the download would shift the pages and repeat lines
		now := time.Now().UTC()
		filter.To = &now
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="findiff-diff-events-`+time.Now().UTC().Format("20060102-150405")+`.csv"`)
	// UTF-8 BOM so Excel decodes accented values correctly.
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))

	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"detected_at", "table_name", "category", "change_type", "primary_key", "expected", "review_status", "assignee", "ticket", "comments", "old_values", "new_values"})

	written := 0
	for written < exportMaxRows {
		filter.Offset = written
		events, err := s.store.ListDiffEvents(r.Context(), filter)
		if err != nil {
			// Headers are already sent, so the status can't change; log it and
			// end the stream. A truncated file is visible as a short row count.
			s.telemetry.Emit(r.Context(), "DIFF_EXPORT_FAILED", "api", "ERROR", nil, "diff event export failed: "+err.Error(), nil)
			break
		}
		if len(events) == 0 {
			break
		}
		for _, e := range events {
			_ = cw.Write(exportRow(e))
		}
		written += len(events)
		if len(events) < exportPageSize {
			break
		}
	}
	cw.Flush()
}

func exportRow(e store.DiffEvent) []string {
	expected := "false"
	if e.Expected {
		expected = "true"
	}
	return []string{
		e.DetectedAt.UTC().Format(time.RFC3339),
		csvSafe(e.TableName),
		csvSafe(e.CategoryPosition),
		e.ChangeType,
		csvSafe(common.ShowNull(e.RowPrimaryKey)),
		expected,
		e.ReviewStatus,
		csvSafe(e.Assignee),
		csvSafe(e.TicketRef),
		strconv.Itoa(e.CommentCount),
		csvSafe(common.ShowNullJSON(e.OldValuesJSON)),
		csvSafe(common.ShowNullJSON(e.NewValuesJSON)),
	}
}
