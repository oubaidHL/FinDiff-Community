// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/networkini/findiff/backend/internal/dailysummary"
)

// SetSummaryService enables the AI daily-summary endpoints.
func (s *Server) SetSummaryService(svc *dailysummary.Service) { s.summary = svc }

func (s *Server) handleGetSummaryConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.summary.LoadConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleSaveSummaryConfig(w http.ResponseWriter, r *http.Request) {
	var cfg dailysummary.Config
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if cfg.Hour < 0 || cfg.Hour > 23 {
		writeError(w, http.StatusBadRequest, "hour must be between 0 and 23")
		return
	}
	if cfg.Language != "en" && cfg.Language != "fr" {
		writeError(w, http.StatusBadRequest, "language must be en or fr")
		return
	}
	if err := s.summary.SaveConfig(r.Context(), cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type summaryPreviewRequest struct {
	DatabaseID string `json:"database_id"`
	Send       bool   `json:"send"` // also deliver it through the alert channels
}

// handleSummaryPreview generates today's summary for one database on demand,
// using the saved settings. With send=true it is also delivered; either way it
// does not count as the day's scheduled run.
func (s *Server) handleSummaryPreview(w http.ResponseWriter, r *http.Request) {
	var req summaryPreviewRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DatabaseID == "" {
		writeError(w, http.StatusBadRequest, "database_id is required")
		return
	}
	cfg, err := s.summary.LoadConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	text, err := s.summary.Generate(ctx, req.DatabaseID, cfg)
	if errors.Is(err, dailysummary.ErrNothingToReport) {
		writeJSON(w, http.StatusOK, map[string]interface{}{"summary": "", "nothing_to_report": true})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if req.Send {
		s.summary.Send(ctx, req.DatabaseID, text)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"summary": text, "nothing_to_report": false, "sent": req.Send})
}
