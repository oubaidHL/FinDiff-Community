// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/store"
)

type schemaChangesPage struct {
	Changes []store.SchemaChangeRow `json:"changes"`
	Total   int64                   `json:"total"`
}

// handleListSchemaChanges lists structure (DDL) changes detected for a database.
func (s *Server) handleListSchemaChanges(w http.ResponseWriter, r *http.Request) {
	limit, offset := parseLimitOffset(r, 50)
	from, to := parseTimeRange(r)
	filter := store.SchemaChangeFilter{
		DatabaseID: chi.URLParam(r, "id"),
		Kind:       r.URL.Query().Get("kind"),
		TableName:  r.URL.Query().Get("table_name"),
		From:       from, To: to,
		Limit: limit, Offset: offset,
	}
	changes, err := s.store.ListSchemaChanges(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	total, err := s.store.CountSchemaChanges(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, schemaChangesPage{Changes: changes, Total: total})
}
