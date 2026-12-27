// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/quality"
	"github.com/networkini/findiff/backend/internal/store"
)

func (s *Server) SetQualityService(q *quality.Service) { s.quality = q }

func (s *Server) handleListQualityRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.ListQualityRules(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) handleCreateQualityRule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string   `json:"name"`
		Table   string   `json:"table"`
		Kind    string   `json:"kind"`
		Columns []string `json:"columns"`
		Min     *float64 `json:"min"`
		Max     *float64 `json:"max"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	id, err := s.quality.CreateRule(r.Context(), store.QualityRule{
		DatabaseID: chi.URLParam(r, "id"), Name: req.Name, Table: req.Table, Kind: req.Kind,
		Columns: req.Columns, Min: req.Min, Max: req.Max, CreatedBy: actorName(r),
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) handleRunQualityRules(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	rules, err := s.quality.RunAll(ctx, chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) handleSetQualityRuleEnabled(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.store.SetQualityRuleEnabled(r.Context(), chi.URLParam(r, "id"), req.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteQualityRule(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteQualityRule(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
