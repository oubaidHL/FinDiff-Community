// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/importexport"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// handleExportMappingTemplate generates the data-dictionary spreadsheet: one
// table row plus one row per column, pre-filled from any existing mapping,
// so a business user can fill in the rest offline and hand it back.
func (s *Server) handleExportMappingTemplate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	adapter, dbCfg, err := s.openAdapter(ctx, id)
	if dbCfg == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "connection failed: "+err.Error())
		return
	}
	defer adapter.Close()

	tables, err := adapter.GetMetadata(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, "metadata scan failed: "+err.Error())
		return
	}

	tableMappings, err := s.store.ListTableMappings(ctx, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	columnMappingsByTableID := make(map[string][]store.ColumnMapping, len(tableMappings))
	for _, tm := range tableMappings {
		cols, err := s.store.ListColumnMappings(ctx, tm.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		columnMappingsByTableID[tm.ID] = cols
	}

	rows := importexport.BuildRows(tables, tableMappings, columnMappingsByTableID)

	format := r.URL.Query().Get("format")
	filename := fmt.Sprintf("findiff-mapping-%s", dbCfg.Name)
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, filename))
		if err := importexport.WriteCSV(w, rows); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}

	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.xlsx"`, filename))
	if err := importexport.WriteXLSX(w, rows); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// handleImportMappingTemplate re-applies a filled-in template: every row is
// validated against a fresh metadata scan before being written, and rows
// that don't match the live schema are reported back rather than applied.
func (s *Server) handleImportMappingTemplate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "expected a multipart file upload under field \"file\"")
		return
	}
	defer file.Close()

	adapter, dbCfg, err := s.openAdapter(ctx, id)
	if dbCfg == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "connection failed: "+err.Error())
		return
	}
	defer adapter.Close()

	liveTables, err := adapter.GetMetadata(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, "metadata scan failed: "+err.Error())
		return
	}

	var rows []importexport.Row
	if strings.HasSuffix(strings.ToLower(header.Filename), ".csv") {
		rows, err = importexport.ReadCSV(file)
	} else {
		rows, err = importexport.ReadXLSX(file)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not parse uploaded file: "+err.Error())
		return
	}

	result, err := importexport.ApplyRows(ctx, s.store, id, liveTables, rows)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.scheduler.Reload(ctx); err != nil {
		s.telemetry.Emit(ctx, "SCHEDULER_RELOAD_FAILED", "scheduler", "WARN", nil, err.Error(), nil)
	}

	eventType := "IMPORT_COMPLETED"
	severity := telemetry.Info
	if len(result.Errors) > 0 {
		eventType = "IMPORT_COMPLETED_WITH_ERRORS"
		severity = telemetry.Warn
	}
	s.telemetry.Emit(ctx, eventType, "importexport", severity, &id,
		fmt.Sprintf("imported %d table(s), %d column(s), %d error(s)", result.AppliedTables, result.AppliedColumns, len(result.Errors)), nil)

	writeJSON(w, http.StatusOK, result)
}
