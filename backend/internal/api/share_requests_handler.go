// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/dumps"
)

func requestError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, dumps.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, dumps.ErrAlreadyDecided):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, dumps.ErrOwnRequest):
		writeError(w, http.StatusForbidden, err.Error())
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

// ---- editor and up ---------------------------------------------------------------

// handleListShareable shows metadata only: no file name, no logs, no way to download.
func (s *Server) handleListShareable(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	list, err := s.dumps.ListShareable(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateShareRequest(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req struct {
		JobID          string `json:"job_id"`
		Reason         string `json:"reason"`
		TTLHours       int    `json:"ttl_hours"`
		MaxDownloads   int    `json:"max_downloads"`
		RecipientEmail string `json:"recipient_email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	id, err := s.dumps.RequestShare(r.Context(), dumps.RequestInput{
		JobID: req.JobID, RequestedBy: actorName(r), Reason: req.Reason, TTLHours: req.TTLHours, MaxDownloads: req.MaxDownloads, RecipientEmail: req.RecipientEmail,
	})
	if err != nil {
		requestError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) handleMyShareRequests(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListShareRequests(r.Context(), "", actorName(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCancelShareRequest(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	if err := s.dumps.CancelRequest(r.Context(), chi.URLParam(r, "id"), actorName(r)); err != nil {
		requestError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRevealShareLink gives the requester their approved link once.
func (s *Server) handleRevealShareLink(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	link, err := s.dumps.RevealLink(r.Context(), chi.URLParam(r, "id"), actorName(r))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"url": link})
}

// ---- admin ---------------------------------------------------------------------------------

func (s *Server) handleListShareRequests(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListShareRequests(r.Context(), r.URL.Query().Get("status"), "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleApproveShareRequest(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req struct {
		Note         string `json:"note"`
		TTLHours     int    `json:"ttl_hours"`
		MaxDownloads int    `json:"max_downloads"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	res, err := s.dumps.ApproveRequest(r.Context(), chi.URLParam(r, "id"), actorName(r), req.Note, publicBaseURL(r), req.TTLHours, req.MaxDownloads)
	if err != nil {
		requestError(w, err)
		return
	}
	// The link is deliberately not in this response: the requester reveals it.
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRejectShareRequest(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if err := s.dumps.RejectRequest(r.Context(), chi.URLParam(r, "id"), actorName(r), req.Note); err != nil {
		requestError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
