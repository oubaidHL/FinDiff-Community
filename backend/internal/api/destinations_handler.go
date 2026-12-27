// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/dumps"
	"github.com/networkini/findiff/backend/internal/remote"
)

type destinationRequest struct {
	Name     string        `json:"name"`
	Config   remote.Config `json:"config"`
	KeepLast int           `json:"keep_last"`
}

func (s *Server) handleListDestinations(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	list, err := s.dumps.ListDestinations(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateDestination(w http.ResponseWriter, r *http.Request) {
	s.saveDestination(w, r, "")
}

func (s *Server) handleUpdateDestination(w http.ResponseWriter, r *http.Request) {
	s.saveDestination(w, r, chi.URLParam(r, "id"))
}

func (s *Server) saveDestination(w http.ResponseWriter, r *http.Request, id string) {
	if !s.dumpsReady(w) {
		return
	}
	var req destinationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	saved, note, err := s.dumps.SaveDestination(r.Context(), id, dumps.DestinationInput{Name: req.Name, Config: req.Config, KeepLast: req.KeepLast}, actorName(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	status := http.StatusOK
	if id == "" {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]string{"id": saved, "note": note})
}

// handleTestDestination checks settings that are not saved yet (or saved ones, with secrets left blank).
func (s *Server) handleTestDestination(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req struct {
		ID     string        `json:"id"` // an existing destination whose stored secrets fill the blanks
		Config remote.Config `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	cfg := req.Config
	if req.ID != "" {
		if cur, _ := s.store.GetDumpDestination(r.Context(), req.ID); cur != nil {
			if old, err := s.dumps.StoredConfig(cur); err == nil {
				cfg = cfg.MergeSecrets(old)
			}
		}
	}
	if err := cfg.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hostKey, err := s.dumps.TestDestination(r.Context(), cfg)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "host_key": hostKey})
}

func (s *Server) handleDeleteDestination(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	id := chi.URLParam(r, "id")
	if name, err := s.dumps.DestinationInUse(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	} else if name != "" {
		writeError(w, http.StatusConflict, "the schedule \""+name+"\" sends to this destination: change or delete it first")
		return
	}
	if err := s.store.DeleteDumpDestination(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSendDump(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req struct {
		DestinationID string `json:"destination_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DestinationID == "" {
		writeError(w, http.StatusBadRequest, "choose a destination")
		return
	}
	id, err := s.dumps.StartSend(r.Context(), chi.URLParam(r, "id"), req.DestinationID, actorName(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": id})
}
