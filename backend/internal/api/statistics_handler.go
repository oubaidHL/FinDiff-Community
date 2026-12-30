// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/statswatch"
)

func (s *Server) SetStatisticsService(svc *statswatch.Service) { s.stats = svc }

func statisticsError(w http.ResponseWriter, err error, otherwise int) {
	switch {
	case errors.Is(err, statswatch.ErrNotFound):
		otherwise = http.StatusNotFound
	case errors.Is(err, statswatch.ErrRunning):
		otherwise = http.StatusConflict
	}
	writeError(w, otherwise, err.Error())
}

func (s *Server) handleGetStatistics(w http.ResponseWriter, r *http.Request) {
	v, err := s.stats.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		statisticsError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleGetStatisticsParts(w http.ResponseWriter, r *http.Request) {
	parts, err := s.stats.Parts(r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("table"))
	if err != nil {
		statisticsError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, parts)
}

// handleCheckStatistics reads the statistics now. The check goes on when the browser is closed.
func (s *Server) handleCheckStatistics(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Minute)
	defer cancel()
	if err := s.stats.Check(ctx, id); err != nil {
		statisticsError(w, err, http.StatusBadGateway)
		return
	}
	s.handleGetStatistics(w, r)
}

func (s *Server) handleSaveStatisticsSettings(w http.ResponseWriter, r *http.Request) {
	var set statswatch.Settings
	if err := json.NewDecoder(r.Body).Decode(&set); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.stats.SaveSettings(r.Context(), chi.URLParam(r, "id"), set); err != nil {
		statisticsError(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSilenceStatistics(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind    string `json:"kind"`
		Subject string `json:"subject"`
		Key     string `json:"key"`
		Hours   int    `json:"hours"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	id, err := s.stats.Silence(r.Context(), chi.URLParam(r, "id"), req.Kind, req.Subject, req.Key, req.Hours, actorName(r))
	if err != nil {
		statisticsError(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) handleDeleteStatisticsSilence(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteStatsSilence(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
