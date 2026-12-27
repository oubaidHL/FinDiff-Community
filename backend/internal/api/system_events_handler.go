// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"

	"github.com/networkini/findiff/backend/internal/store"
)

type appEventsPage struct {
	Events []store.AppEvent `json:"events"`
	Total  int64            `json:"total"`
}

func (s *Server) handleListSystemEvents(w http.ResponseWriter, r *http.Request) {
	limit, offset := parseLimitOffset(r, 50)
	from, to := parseTimeRange(r)

	filter := store.AppEventFilter{
		EventType:    r.URL.Query().Get("event_type"),
		SourceModule: r.URL.Query().Get("source_module"),
		Severity:     r.URL.Query().Get("severity"),
		DatabaseID:   r.URL.Query().Get("database_id"),
		From:         from,
		To:           to,
		Limit:        limit,
		Offset:       offset,
	}

	events, err := s.store.ListAppEvents(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	total, err := s.store.CountAppEvents(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, appEventsPage{Events: events, Total: total})
}
