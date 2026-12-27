// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"fmt"
	"net/http"

	"github.com/networkini/findiff/backend/internal/report"
)

// handleComplianceReport renders every diff_event for a database and date
// range into a PDF (internal/report.GenerateComplianceReport) and streams
// it back as a direct file download — mirroring how the existing xlsx
// mapping-template export already works, just a different content type.
// from/to are required here (unlike the optional diff-events list filter),
// since a report with no bounds isn't a meaningful "period" to certify.
func (s *Server) handleComplianceReport(w http.ResponseWriter, r *http.Request) {
	databaseID := r.URL.Query().Get("database_id")
	if databaseID == "" {
		writeError(w, http.StatusBadRequest, "database_id is required")
		return
	}

	from, to := parseTimeRange(r)
	if from == nil || to == nil {
		writeError(w, http.StatusBadRequest, "from and to are required (RFC3339)")
		return
	}

	pdfBytes, err := report.GenerateComplianceReport(r.Context(), s.store, report.ComplianceReportParams{
		DatabaseID: databaseID,
		From:       *from,
		To:         *to,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="findiff-compliance-report-%s.pdf"`, from.UTC().Format("20060102")))
	w.WriteHeader(http.StatusOK)
	w.Write(pdfBytes)
}
