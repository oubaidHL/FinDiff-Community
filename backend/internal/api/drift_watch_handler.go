// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/store"
)

const (
	minDriftInterval = 5
	maxDriftInterval = 7 * 24 * 60
)

type driftWatchRequest struct {
	Name            string `json:"name"`
	DatabaseAID     string `json:"database_a_id"`
	DatabaseBID     string `json:"database_b_id"`
	IntervalMinutes int    `json:"interval_minutes"`
	Enabled         *bool  `json:"enabled"`
}

func (s *Server) validateDriftWatch(ctx context.Context, req driftWatchRequest) string {
	if strings.TrimSpace(req.Name) == "" {
		return "name is required"
	}
	if req.DatabaseAID == "" || req.DatabaseBID == "" {
		return "both databases are required"
	}
	if req.DatabaseAID == req.DatabaseBID {
		return "choose two different databases to compare"
	}
	if req.IntervalMinutes < minDriftInterval || req.IntervalMinutes > maxDriftInterval {
		return "interval_minutes must be between 5 and 10080"
	}
	for _, id := range []string{req.DatabaseAID, req.DatabaseBID} {
		d, err := s.store.GetMonitoredDatabase(ctx, id)
		if err != nil || d == nil {
			return "unknown database: " + id
		}
	}
	return ""
}

func (s *Server) handleListDriftWatches(w http.ResponseWriter, r *http.Request) {
	watches, err := s.store.ListDriftWatches(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, watches)
}

func (s *Server) handleCreateDriftWatch(w http.ResponseWriter, r *http.Request) {
	var req driftWatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if msg := s.validateDriftWatch(r.Context(), req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	enabled := req.Enabled == nil || *req.Enabled
	id, err := s.store.CreateDriftWatch(r.Context(), store.DriftWatch{Name: strings.TrimSpace(req.Name), DatabaseAID: req.DatabaseAID, DatabaseBID: req.DatabaseBID, IntervalMinutes: req.IntervalMinutes, Enabled: enabled})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

func (s *Server) handleUpdateDriftWatch(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req driftWatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	existing, err := s.store.GetDriftWatch(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		writeError(w, http.StatusNotFound, "drift check not found")
		return
	}
	if msg := s.validateDriftWatch(r.Context(), req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	enabled := existing.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if err := s.store.UpdateDriftWatch(r.Context(), store.DriftWatch{ID: id, Name: strings.TrimSpace(req.Name), DatabaseAID: req.DatabaseAID, DatabaseBID: req.DatabaseBID, IntervalMinutes: req.IntervalMinutes, Enabled: enabled}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDeleteDriftWatch(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteDriftWatch(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleRunDriftWatch runs one check now and returns its updated state.
func (s *Server) handleRunDriftWatch(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Minute)
	defer cancel()
	watch, err := s.snapshots.RunDriftWatchNow(ctx, chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, watch)
}
