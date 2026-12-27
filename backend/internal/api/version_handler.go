// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/networkini/findiff/backend/internal/updatecheck"
)

// SetUpdateChecker enables the version endpoints' update information.
func (s *Server) SetUpdateChecker(c *updatecheck.Checker) { s.updates = c }

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	if s.updates == nil {
		writeJSON(w, http.StatusOK, updatecheck.Status{})
		return
	}
	writeJSON(w, http.StatusOK, s.updates.Status())
}

// handleCheckVersion lets an administrator ask now instead of waiting for the next scheduled check.
func (s *Server) handleCheckVersion(w http.ResponseWriter, r *http.Request) {
	if s.updates == nil {
		writeError(w, http.StatusServiceUnavailable, "update checks are not available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.updates.CheckNow(ctx))
}
