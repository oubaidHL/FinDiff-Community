// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/diffengine"
	"github.com/networkini/findiff/backend/internal/rolegen"
	"github.com/networkini/findiff/backend/internal/store"
)

type createDatabaseRequest struct {
	Name                    string `json:"name"`
	EngineType              string `json:"engine_type"`
	ConnectionString        string `json:"connection_string"`
	SnapshotIntervalSeconds int    `json:"snapshot_interval_seconds"`
}

type databaseResponse struct {
	ID                      string    `json:"id"`
	Name                    string    `json:"name"`
	EngineType              string    `json:"engine_type"`
	SnapshotIntervalSeconds int       `json:"snapshot_interval_seconds"`
	IsActive                bool      `json:"is_active"`
	CreatedAt               time.Time `json:"created_at"`
}

func toResponse(d store.MonitoredDatabase) databaseResponse {
	return databaseResponse{
		ID:                      d.ID,
		Name:                    d.Name,
		EngineType:              d.EngineType,
		SnapshotIntervalSeconds: d.SnapshotIntervalSeconds,
		IsActive:                d.IsActive,
		CreatedAt:               d.CreatedAt,
	}
}

func (s *Server) handleListDatabases(w http.ResponseWriter, r *http.Request) {
	dbs, err := s.store.ListMonitoredDatabases(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := make([]databaseResponse, len(dbs))
	for i, d := range dbs {
		resp[i] = toResponse(d)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCreateDatabase(w http.ResponseWriter, r *http.Request) {
	var req createDatabaseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == "" || req.EngineType == "" || req.ConnectionString == "" {
		writeError(w, http.StatusBadRequest, "name, engine_type and connection_string are required")
		return
	}

	encrypted, err := s.box.Encrypt(req.ConnectionString)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt connection string")
		return
	}

	id, err := s.store.CreateMonitoredDatabase(r.Context(), store.MonitoredDatabase{
		Name:                      req.Name,
		EngineType:                req.EngineType,
		ConnectionStringEncrypted: encrypted,
		SnapshotIntervalSeconds:   req.SnapshotIntervalSeconds,
		IsActive:                  true,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.scheduler.Reload(r.Context()); err != nil {
		s.telemetry.Emit(r.Context(), "SCHEDULER_RELOAD_FAILED", "scheduler", "WARN", nil, err.Error(), nil)
	}

	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

type updateDatabaseRequest struct {
	Name                    string `json:"name"`
	ConnectionString        string `json:"connection_string"` // empty = leave the stored one unchanged
	SnapshotIntervalSeconds int    `json:"snapshot_interval_seconds"`
	IsActive                bool   `json:"is_active"`
}

// handleUpdateDatabase covers rename, connection-string change, interval
// change, and pause/resume (is_active) in one call — engine_type is
// deliberately not editable, since every adapter is keyed by it and
// changing it out from under an existing connection string/schema
// wouldn't mean anything sensible. Applies immediately: the scheduler is
// reloaded so an interval or pause change takes effect on its very next
// tick rather than waiting for a restart.
func (s *Server) handleUpdateDatabase(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	existing, err := s.store.GetMonitoredDatabase(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}

	var req updateDatabaseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}

	var encryptedPtr *string
	if req.ConnectionString != "" {
		encrypted, err := s.box.Encrypt(req.ConnectionString)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to encrypt connection string")
			return
		}
		encryptedPtr = &encrypted
	}

	if err := s.store.UpdateMonitoredDatabase(r.Context(), id, req.Name, encryptedPtr, req.SnapshotIntervalSeconds, req.IsActive); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.scheduler.Reload(r.Context()); err != nil {
		s.telemetry.Emit(r.Context(), "SCHEDULER_RELOAD_FAILED", "scheduler", "WARN", nil, err.Error(), nil)
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleDeleteDatabase removes the database registration and everything
// FinDiff derived from monitoring it (see store.DeleteMonitoredDatabase for
// exactly what cascades and what's deliberately preserved).
func (s *Server) handleDeleteDatabase(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	if err := s.store.DeleteMonitoredDatabase(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.scheduler.Reload(r.Context()); err != nil {
		s.telemetry.Emit(r.Context(), "SCHEDULER_RELOAD_FAILED", "scheduler", "WARN", nil, err.Error(), nil)
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// openAdapter loads a monitored database's config, decrypts its connection
// string, and builds the matching engine adapter.
func (s *Server) openAdapter(ctx context.Context, id string) (adapters.DBAdapter, *store.MonitoredDatabase, error) {
	dbCfg, err := s.store.GetMonitoredDatabase(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if dbCfg == nil {
		return nil, nil, nil
	}

	connStr, err := s.box.DecryptConnection(dbCfg.ConnectionStringEncrypted)
	if err != nil {
		return nil, dbCfg, err
	}

	adapter, err := registry.Open(ctx, dbCfg.EngineType, connStr)
	return adapter, dbCfg, err
}

func (s *Server) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	adapter, dbCfg, err := s.openAdapter(ctx, id)
	if dbCfg == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	if err != nil {
		s.telemetry.Emit(ctx, "ADAPTER_CONN_FAILED", "adapters."+dbCfg.EngineType, "ERROR", &id, err.Error(), nil)
		writeError(w, http.StatusBadGateway, "connection failed: "+err.Error())
		return
	}
	defer adapter.Close()

	if _, err := adapter.GetMetadata(ctx); err != nil {
		s.telemetry.Emit(ctx, "ADAPTER_CONN_FAILED", "adapters."+dbCfg.EngineType, "ERROR", &id, err.Error(), nil)
		writeError(w, http.StatusBadGateway, "connection failed: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleScanMetadata(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	adapter, dbCfg, err := s.openAdapter(ctx, id)
	if dbCfg == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	if err != nil {
		s.telemetry.Emit(ctx, "ADAPTER_CONN_FAILED", "adapters."+dbCfg.EngineType, "ERROR", &id, err.Error(), nil)
		writeError(w, http.StatusBadGateway, "connection failed: "+err.Error())
		return
	}
	defer adapter.Close()

	tables, err := adapter.GetMetadata(ctx)
	if err != nil {
		s.telemetry.Emit(ctx, "ADAPTER_CONN_FAILED", "adapters."+dbCfg.EngineType, "ERROR", &id, err.Error(), nil)
		writeError(w, http.StatusBadGateway, "metadata scan failed: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, tables)
}

// handleTriggerSnapshot runs a snapshot immediately rather than waiting for
// the scheduler's next tick — mainly useful for testing a new mapping. The scan goes on when the
// browser is closed: only the answer is lost then, not the work.
func (s *Server) handleTriggerSnapshot(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), diffengine.ScanTimeout)
	defer cancel()

	results, err := s.snapshots.SnapshotDatabase(ctx, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, toSnapshotResultResponses(results))
}

type snapshotResultResponse struct {
	TableName string `json:"table_name"`
	RowCount  int    `json:"row_count"`
	DiffCount int    `json:"diff_count"`
	FirstEver bool   `json:"first_ever"`
	Unchanged bool   `json:"unchanged"`
	Error     string `json:"error,omitempty"`
}

// handleReadOnlyRoleSQL generates the exact GRANT SQL for a dedicated,
// read-only database role scoped to this database's mapped tables — the
// role FinDiff's own README recommends connecting with, but which nobody
// should have to hand-derive per engine themselves. Defaults to tables
// flagged is_monitored; ?scope=all includes every mapped table instead.
// Requires at least one table_mappings row to exist (i.e. metadata has been
// scanned and mapped at least once) — it deliberately does not fall back to
// a live re-scan, so this always reflects what's actually being monitored.
func (s *Server) handleReadOnlyRoleSQL(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	dbCfg, err := s.store.GetMonitoredDatabase(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if dbCfg == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}

	var mappings []store.TableMapping
	if r.URL.Query().Get("scope") == "all" {
		mappings, err = s.store.ListTableMappings(r.Context(), id)
	} else {
		mappings, err = s.store.ListMonitoredTableMappings(r.Context(), id)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(mappings) == 0 {
		writeError(w, http.StatusBadRequest, "no mapped tables found — scan this database's metadata and map at least one table first")
		return
	}

	tables := make([]string, len(mappings))
	for i, m := range mappings {
		tables[i] = m.RawTableName
	}

	result, err := rolegen.Generate(dbCfg.EngineType, r.URL.Query().Get("role"), tables)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, result)
}

type tableScanFootprintResponse struct {
	TableName        string    `json:"table_name"`
	Strategy         string    `json:"strategy"`
	RunCount         int       `json:"run_count"`
	AvgDurationMs    int64     `json:"avg_duration_ms"`
	LastDurationMs   int64     `json:"last_duration_ms"`
	TotalRowsScanned int64     `json:"total_rows_scanned"`
	LastRunAt        time.Time `json:"last_run_at"`
	LastError        string    `json:"last_error,omitempty"`
}

// handleScanFootprint reports, per monitored table, how much work recent
// snapshot runs actually did — run count, duration, and rows scanned —
// computed from backend/internal/store.ScanFootprint over the last ?days
// (default 7). Lets a DBA see FinDiff's real impact on their database
// instead of taking "it's efficient" on faith.
func (s *Server) handleScanFootprint(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			days = parsed
		}
	}
	since := time.Now().UTC().AddDate(0, 0, -days)

	footprint, err := s.store.ScanFootprint(r.Context(), id, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := make([]tableScanFootprintResponse, len(footprint))
	for i, f := range footprint {
		resp[i] = tableScanFootprintResponse{
			TableName:        f.TableName,
			Strategy:         f.Strategy,
			RunCount:         f.RunCount,
			AvgDurationMs:    f.AvgDurationMs,
			LastDurationMs:   f.LastDurationMs,
			TotalRowsScanned: f.TotalRowsScanned,
			LastRunAt:        f.LastRunAt,
			LastError:        f.LastError,
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func toSnapshotResultResponses(results []diffengine.SnapshotResult) []snapshotResultResponse {
	out := make([]snapshotResultResponse, len(results))
	for i, r := range results {
		resp := snapshotResultResponse{
			TableName: r.TableName,
			RowCount:  r.RowCount,
			DiffCount: r.DiffCount,
			FirstEver: r.FirstEver,
			Unchanged: r.Unchanged,
		}
		if r.Error != nil {
			resp.Error = r.Error.Error()
		}
		out[i] = resp
	}
	return out
}
