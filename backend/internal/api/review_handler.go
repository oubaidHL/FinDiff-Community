// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/store"
)

const (
	maxTicketRefLen  = 200
	maxCommentLen    = 2000
	maxBulkAckEvents = 1000
)

type reviewRequest struct {
	Status    *string `json:"status"`
	Assignee  *string `json:"assignee"`
	TicketRef *string `json:"ticket_ref"`
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// handleReviewEvent updates an event's review state: acknowledge/reopen,
// assign to a user, and link a change ticket. Only the fields present in the
// request change.
func (s *Server) handleReviewEvent(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	user, ok := currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req reviewRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Status == nil && req.Assignee == nil && req.TicketRef == nil {
		writeError(w, http.StatusBadRequest, "nothing to update")
		return
	}
	if req.Status != nil && *req.Status != store.ReviewOpen && *req.Status != store.ReviewAcknowledged {
		writeError(w, http.StatusBadRequest, "status must be open or acknowledged")
		return
	}
	if req.TicketRef != nil {
		t := strings.TrimSpace(*req.TicketRef)
		if len([]rune(t)) > maxTicketRefLen || hasControlChars(t) {
			writeError(w, http.StatusBadRequest, "ticket reference is too long or contains control characters")
			return
		}
		req.TicketRef = &t
	}
	if req.Assignee != nil && *req.Assignee != "" {
		names, err := s.store.ListUsernames(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		found := false
		for _, n := range names {
			if n == *req.Assignee {
				found = true
				break
			}
		}
		if !found {
			writeError(w, http.StatusBadRequest, "unknown user: "+*req.Assignee)
			return
		}
	}

	exists, err := s.store.EventExists(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "event not found")
		return
	}
	if err := s.store.UpsertEventReview(r.Context(), id, store.EventReviewUpdate{Status: req.Status, Assignee: req.Assignee, TicketRef: req.TicketRef}, user.Username); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type acknowledgeRequest struct {
	IDs []string `json:"ids"`
}

// handleAcknowledgeEvents acknowledges many events at once (the "acknowledge
// everything on this page" action).
func (s *Server) handleAcknowledgeEvents(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req acknowledgeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "ids is required")
		return
	}
	if len(req.IDs) > maxBulkAckEvents {
		writeError(w, http.StatusBadRequest, "too many events in one request (max 1000)")
		return
	}
	n, err := s.store.AcknowledgeEvents(r.Context(), req.IDs, user.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"acknowledged": n})
}

func (s *Server) handleListEventComments(w http.ResponseWriter, r *http.Request) {
	comments, err := s.store.ListEventComments(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, comments)
}

type commentRequest struct {
	Body string `json:"body"`
}

func (s *Server) handleAddEventComment(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	user, ok := currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req commentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	body := strings.TrimSpace(req.Body)
	if body == "" || len([]rune(body)) > maxCommentLen {
		writeError(w, http.StatusBadRequest, "comment must be 1 to 2000 characters")
		return
	}
	exists, err := s.store.EventExists(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "event not found")
		return
	}
	c, err := s.store.AddEventComment(r.Context(), id, user.Username, body)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// handleAssignableUsers lists usernames for the assignee picker. Readable by
// any signed-in user (the full user list is admin-only) and exposes names only.
func (s *Server) handleAssignableUsers(w http.ResponseWriter, r *http.Request) {
	names, err := s.store.ListUsernames(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, names)
}
