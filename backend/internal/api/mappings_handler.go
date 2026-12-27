// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/store"
)

type tableMappingResponse struct {
	ID               string  `json:"id"`
	RawTableName     string  `json:"raw_table_name"`
	BusinessLabel    string  `json:"business_label"`
	CategoryPosition string  `json:"category_position"`
	Description      string  `json:"description"`
	IsMonitored      bool    `json:"is_monitored"`
	IsAIGenerated    bool    `json:"is_ai_generated"`
	GroupID          *string `json:"group_id,omitempty"`

	ScanStrategy            string `json:"scan_strategy"`
	WatermarkColumn         string `json:"watermark_column,omitempty"`
	FullReconcileEveryNRuns int    `json:"full_reconcile_every_n_runs"`
	RunsSinceReconcile      int    `json:"runs_since_reconcile"`
	SnapshotIntervalSeconds *int   `json:"snapshot_interval_seconds,omitempty"`
	LargeTableAck           bool   `json:"large_table_ack"`
}

func toTableMappingResponse(m store.TableMapping) tableMappingResponse {
	return tableMappingResponse{
		ID:               m.ID,
		RawTableName:     m.RawTableName,
		BusinessLabel:    m.BusinessLabel,
		CategoryPosition: m.CategoryPosition,
		Description:      m.Description,
		IsMonitored:      m.IsMonitored,
		IsAIGenerated:    m.IsAIGenerated,
		GroupID:          m.GroupID,

		ScanStrategy:            m.ScanStrategy,
		WatermarkColumn:         m.WatermarkColumn,
		FullReconcileEveryNRuns: m.FullReconcileEveryNRuns,
		RunsSinceReconcile:      m.RunsSinceReconcile,
		SnapshotIntervalSeconds: m.SnapshotIntervalSeconds,
		LargeTableAck:           m.LargeTableAck,
	}
}

func (s *Server) handleListTableMappings(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")
	mappings, err := s.store.ListTableMappings(r.Context(), databaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := make([]tableMappingResponse, len(mappings))
	for i, m := range mappings {
		resp[i] = toTableMappingResponse(m)
	}
	writeJSON(w, http.StatusOK, resp)
}

type upsertTableMappingRequest struct {
	BusinessLabel    string  `json:"business_label"`
	CategoryPosition string  `json:"category_position"`
	Description      string  `json:"description"`
	IsMonitored      bool    `json:"is_monitored"`
	IsAIGenerated    bool    `json:"is_ai_generated"`
	GroupID          *string `json:"group_id"`
}

// pathName reads a table or column name from the address. The router hands out the raw text as soon
// as the address holds an escape it would not have written itself, and browsers escape more than it
// does: ACCOUNTS$HIST arrives as ACCOUNTS%24HIST, which is not the name of any table.
func pathName(r *http.Request, param string) string {
	raw := chi.URLParam(r, param)
	if r.URL.RawPath == "" {
		return raw // already decoded
	}
	if name, err := url.PathUnescape(raw); err == nil {
		return name
	}
	return raw
}

func (s *Server) handleUpsertTableMapping(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")
	tableName := pathName(r, "tableName")

	var req upsertTableMappingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Switching a table off is always possible, also when it is gone from the database.
	if req.IsMonitored || !s.isMapped(r.Context(), databaseID, tableName) {
		if status, err := s.checkTable(r.Context(), databaseID, tableName); err != nil {
			writeError(w, status, err.Error())
			return
		}
	}

	id, err := s.store.UpsertTableMapping(r.Context(), store.TableMapping{
		DatabaseID:       databaseID,
		RawTableName:     tableName,
		BusinessLabel:    req.BusinessLabel,
		CategoryPosition: req.CategoryPosition,
		Description:      req.Description,
		IsMonitored:      req.IsMonitored,
		IsAIGenerated:    req.IsAIGenerated,
		GroupID:          req.GroupID,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.scheduler.Reload(r.Context()); err != nil {
		s.telemetry.Emit(r.Context(), "SCHEDULER_RELOAD_FAILED", "scheduler", "WARN", nil, err.Error(), nil)
	}

	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

type updateScanSettingsRequest struct {
	ScanStrategy            string `json:"scan_strategy"`
	WatermarkColumn         string `json:"watermark_column"`
	FullReconcileEveryNRuns int    `json:"full_reconcile_every_n_runs"`
	SnapshotIntervalSeconds *int   `json:"snapshot_interval_seconds"`
	LargeTableAck           bool   `json:"large_table_ack"`
}

// handleUpdateScanSettings configures how a table is scanned for large-
// table cases: full paginated scan (default), or watermark-column
// incremental (Tier 2) with a periodic full-reconciliation cadence to catch
// deletes. Separate from handleUpsertTableMapping since these are an
// operational concern, not a business-label mapping concern.
func (s *Server) handleUpdateScanSettings(w http.ResponseWriter, r *http.Request) {
	tableMappingID := chi.URLParam(r, "tableMappingId")

	var req updateScanSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	switch req.ScanStrategy {
	case "full", "watermark", "oracle_scn", "mssql_change_tracking", "pg_logical", "mysql_binlog":
	default:
		writeError(w, http.StatusBadRequest, "scan_strategy must be \"full\", \"watermark\", \"oracle_scn\", \"mssql_change_tracking\", \"pg_logical\" or \"mysql_binlog\"")
		return
	}
	if req.SnapshotIntervalSeconds != nil && (*req.SnapshotIntervalSeconds < 60 || *req.SnapshotIntervalSeconds > 30*24*3600) {
		writeError(w, http.StatusBadRequest, "snapshot_interval_seconds must be between 60 seconds and 30 days, or null for the database's own interval")
		return
	}
	mapping, err := s.store.GetTableMapping(r.Context(), tableMappingID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if mapping == nil {
		writeError(w, http.StatusNotFound, "table mapping not found")
		return
	}
	dbCfg, err := s.store.GetMonitoredDatabase(r.Context(), mapping.DatabaseID)
	if err != nil || dbCfg == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	if !strategyFitsEngine(req.ScanStrategy, dbCfg.EngineType) {
		writeError(w, http.StatusBadRequest, req.ScanStrategy+" does not work on "+dbCfg.EngineType)
		return
	}
	if req.ScanStrategy != "watermark" {
		req.WatermarkColumn = ""
	}
	if req.ScanStrategy == "watermark" && req.WatermarkColumn == "" {
		writeError(w, http.StatusBadRequest, "watermark_column is required for the watermark strategy")
		return
	}
	if req.ScanStrategy == "watermark" && (req.WatermarkColumn != mapping.WatermarkColumn || mapping.ScanStrategy != "watermark") {
		if status, err := s.checkColumn(r.Context(), dbCfg, mapping.RawTableName, req.WatermarkColumn); err != nil {
			writeError(w, status, err.Error())
			return
		}
	}
	if req.FullReconcileEveryNRuns <= 0 {
		req.FullReconcileEveryNRuns = 20
	}

	if err := s.store.UpdateTableScanSettings(r.Context(), tableMappingID, req.ScanStrategy, req.WatermarkColumn, req.FullReconcileEveryNRuns, req.SnapshotIntervalSeconds, req.LargeTableAck); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.scheduler.Reload(r.Context()); err != nil {
		s.telemetry.Emit(r.Context(), "SCHEDULER_RELOAD_FAILED", "scheduler", "WARN", nil, err.Error(), nil)
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// checkColumn asks the database itself whether the table has this column.
func (s *Server) checkColumn(ctx context.Context, dbCfg *store.MonitoredDatabase, table, column string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	adapter, _, err := s.openAdapter(ctx, dbCfg.ID)
	if err != nil {
		return http.StatusBadGateway, fmt.Errorf("the column could not be checked, because the database does not answer: %w", err)
	}
	defer adapter.Close()
	tables, err := adapter.GetMetadata(ctx)
	if err != nil {
		return http.StatusBadGateway, fmt.Errorf("the column could not be checked, because the database does not answer: %w", err)
	}
	for _, t := range tables {
		if t.QualifiedName() != table {
			continue
		}
		for _, c := range t.Columns {
			if c.ColumnName == column {
				return 0, nil
			}
		}
	}
	return http.StatusBadRequest, fmt.Errorf("table %s has no column %q", table, column)
}

// handleGetUntickedNotice returns the columns that were switched off before switching off had an
// effect, until somebody has read it.
func (s *Server) handleGetUntickedNotice(w http.ResponseWriter, r *http.Request) {
	value, _, err := s.store.GetSetting(r.Context(), store.SettingUntickedNotice)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	list := []store.UntickedColumn{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), &list)
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleDismissUntickedNotice(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetSetting(r.Context(), store.SettingUntickedNotice, ""); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func strategyFitsEngine(strategy, engine string) bool {
	switch strategy {
	case "oracle_scn":
		return engine == "oracle"
	case "mssql_change_tracking":
		return engine == "mssql"
	case "pg_logical":
		return engine == "postgres"
	case "mysql_binlog":
		return engine == "mysql" || engine == "mariadb"
	}
	return true // full and watermark work everywhere
}

type columnMappingResponse struct {
	ID            string `json:"id"`
	RawColumnName string `json:"raw_column_name"`
	BusinessLabel string `json:"business_label"`
	IsMonitored   bool   `json:"is_monitored"`
}

func (s *Server) handleListColumnMappings(w http.ResponseWriter, r *http.Request) {
	tableMappingID := chi.URLParam(r, "tableMappingId")
	mappings, err := s.store.ListColumnMappings(r.Context(), tableMappingID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := make([]columnMappingResponse, len(mappings))
	for i, m := range mappings {
		resp[i] = columnMappingResponse{ID: m.ID, RawColumnName: m.RawColumnName, BusinessLabel: m.BusinessLabel, IsMonitored: m.IsMonitored}
	}
	writeJSON(w, http.StatusOK, resp)
}

type upsertColumnMappingRequest struct {
	BusinessLabel string `json:"business_label"`
	IsMonitored   bool   `json:"is_monitored"`
}

func (s *Server) handleUpsertColumnMapping(w http.ResponseWriter, r *http.Request) {
	tableMappingID := chi.URLParam(r, "tableMappingId")
	columnName := pathName(r, "columnName")

	var req upsertColumnMappingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	id, err := s.store.UpsertColumnMapping(r.Context(), store.ColumnMapping{
		TableMappingID: tableMappingID,
		RawColumnName:  columnName,
		BusinessLabel:  req.BusinessLabel,
		IsMonitored:    req.IsMonitored,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}
