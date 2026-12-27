// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"time"
)

func (s *Server) handleDriftCompare(w http.ResponseWriter, r *http.Request) {
	dbA := r.URL.Query().Get("database_a")
	dbB := r.URL.Query().Get("database_b")
	if dbA == "" || dbB == "" {
		writeError(w, http.StatusBadRequest, "database_a and database_b query params are required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	drift, err := s.snapshots.CompareDatabases(ctx, dbA, dbB)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, drift)
}
