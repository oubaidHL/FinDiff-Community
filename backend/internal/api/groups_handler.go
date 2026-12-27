// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/store"
)

type tableGroupResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func toTableGroupResponse(g store.TableGroup) tableGroupResponse {
	return tableGroupResponse{ID: g.ID, Name: g.Name, Description: g.Description}
}

func (s *Server) handleListTableGroups(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")
	groups, err := s.store.ListTableGroups(r.Context(), databaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := make([]tableGroupResponse, len(groups))
	for i, g := range groups {
		resp[i] = toTableGroupResponse(g)
	}
	writeJSON(w, http.StatusOK, resp)
}

type createTableGroupRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (s *Server) handleCreateTableGroup(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")

	var req createTableGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}

	id, err := s.store.CreateTableGroup(r.Context(), store.TableGroup{
		DatabaseID:  databaseID,
		Name:        req.Name,
		Description: req.Description,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) handleUpdateTableGroup(w http.ResponseWriter, r *http.Request) {
	groupID := chi.URLParam(r, "groupId")

	var req createTableGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}

	if err := s.store.UpdateTableGroup(r.Context(), groupID, req.Name, req.Description); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDeleteTableGroup(w http.ResponseWriter, r *http.Request) {
	groupID := chi.URLParam(r, "groupId")
	if err := s.store.DeleteTableGroup(r.Context(), groupID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleSuggestTableGroups inspects the live schema's foreign keys and
// returns clusters of tables that reference each other — a starting point
// for "these look like one module, group them?" in the Schema Manager UI.
func (s *Server) handleSuggestTableGroups(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	clusters, err := s.snapshots.SuggestGroups(ctx, databaseID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if clusters == nil {
		clusters = [][]string{}
	}
	writeJSON(w, http.StatusOK, clusters)
}
