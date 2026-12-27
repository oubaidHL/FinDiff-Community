// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/store"
)

type diffEventsPage struct {
	Events []store.DiffEvent `json:"events"`
	Total  int64             `json:"total"`
}

// diffEventFilterFromRequest builds the filter shared by the list and export
// endpoints, so an export always matches exactly what the timeline shows.
// Limit/Offset are left for the caller to set.
func diffEventFilterFromRequest(r *http.Request) store.DiffEventFilter {
	from, to := parseTimeRange(r)

	var expected *bool
	if v := r.URL.Query().Get("expected"); v != "" {
		b := v == "true"
		expected = &b
	}

	return store.DiffEventFilter{
		DatabaseID: chi.URLParam(r, "id"),
		ChangeType: r.URL.Query().Get("change_type"),
		TableName:  r.URL.Query().Get("table_name"),
		RowKey:     r.URL.Query().Get("row_key"),
		Review:     r.URL.Query().Get("review"),
		Assignee:   r.URL.Query().Get("assignee"),
		From:       from,
		To:         to,
		Expected:   expected,
	}
}

func (s *Server) handleListDiffEvents(w http.ResponseWriter, r *http.Request) {
	filter := diffEventFilterFromRequest(r)
	filter.Limit, filter.Offset = parseLimitOffset(r, 50)

	events, err := s.store.ListDiffEvents(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	total, err := s.store.CountDiffEvents(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, diffEventsPage{Events: events, Total: total})
}
