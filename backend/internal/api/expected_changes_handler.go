// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/store"
)

type expectedChangeResponse struct {
	ID           string    `json:"id"`
	DatabaseID   string    `json:"database_id"`
	TableName    string    `json:"table_name,omitempty"`
	Description  string    `json:"description"`
	ExpectedFrom time.Time `json:"expected_from"`
	ExpectedTo   time.Time `json:"expected_to"`
	Status       string    `json:"status"`
	CreatedBy    string    `json:"created_by,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

func toExpectedChangeResponse(e store.ExpectedChange) expectedChangeResponse {
	return expectedChangeResponse{
		ID:           e.ID,
		DatabaseID:   e.DatabaseID,
		TableName:    e.TableName,
		Description:  e.Description,
		ExpectedFrom: e.ExpectedFrom,
		ExpectedTo:   e.ExpectedTo,
		Status:       e.Status,
		CreatedBy:    e.CreatedBy,
		CreatedAt:    e.CreatedAt,
	}
}

func (s *Server) handleListExpectedChanges(w http.ResponseWriter, r *http.Request) {
	databaseID := r.URL.Query().Get("database_id")
	if databaseID == "" {
		writeError(w, http.StatusBadRequest, "database_id is required")
		return
	}

	changes, err := s.store.ListExpectedChanges(r.Context(), databaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := make([]expectedChangeResponse, len(changes))
	for i, c := range changes {
		resp[i] = toExpectedChangeResponse(c)
	}
	writeJSON(w, http.StatusOK, resp)
}

type createExpectedChangeRequest struct {
	DatabaseID   string    `json:"database_id"`
	TableName    string    `json:"table_name"`
	Description  string    `json:"description"`
	ExpectedFrom time.Time `json:"expected_from"`
	ExpectedTo   time.Time `json:"expected_to"`
}

func (s *Server) handleCreateExpectedChange(w http.ResponseWriter, r *http.Request) {
	var req createExpectedChangeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.DatabaseID == "" || req.Description == "" || req.ExpectedFrom.IsZero() || req.ExpectedTo.IsZero() {
		writeError(w, http.StatusBadRequest, "database_id, description, expected_from and expected_to are required")
		return
	}
	if req.ExpectedTo.Before(req.ExpectedFrom) {
		writeError(w, http.StatusBadRequest, "expected_to must not be before expected_from")
		return
	}

	var createdBy string
	if sess, ok := auth.SessionFromContext(r.Context()); ok {
		createdBy = sess.Username
	}

	id, err := s.store.CreateExpectedChange(r.Context(), store.ExpectedChange{
		DatabaseID:   req.DatabaseID,
		TableName:    req.TableName,
		Description:  req.Description,
		ExpectedFrom: req.ExpectedFrom,
		ExpectedTo:   req.ExpectedTo,
		CreatedBy:    createdBy,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) handleDeleteExpectedChange(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeleteExpectedChange(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
