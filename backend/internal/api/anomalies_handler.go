// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/store"
)

type anomaliesPage struct {
	Anomalies []store.AnomalyRow `json:"anomalies"`
	Total     int64              `json:"total"`
}

func (s *Server) handleListAnomalies(w http.ResponseWriter, r *http.Request) {
	limit, offset := parseLimitOffset(r, 50)
	filter := store.AnomalyFilter{DatabaseID: chi.URLParam(r, "id"), Kind: r.URL.Query().Get("kind"), Limit: limit, Offset: offset}
	rows, err := s.store.ListAnomalies(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	total, err := s.store.CountAnomalies(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, anomaliesPage{Anomalies: rows, Total: total})
}
