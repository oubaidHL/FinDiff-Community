// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

// handleIntegrityCheck runs the referential-integrity check (orphaned
// foreign-key rows) — works uniformly across all 5 engines.
func (s *Server) handleIntegrityCheck(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	issues, err := s.snapshots.CheckIntegrity(ctx, databaseID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, issues)
}

// handleInvalidObjects lists engine-tracked invalid/broken compiled objects
// (currently Oracle only) — reports "supported: false" for engines with no
// equivalent concept rather than a misleading empty list.
func (s *Server) handleInvalidObjects(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	result, err := s.snapshots.CheckInvalidObjects(ctx, databaseID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleCoverageCheck reports gaps in what is monitored: monitored tables with
// no primary key, and monitored tables depending on unmonitored parents.
func (s *Server) handleCoverageCheck(w http.ResponseWriter, r *http.Request) {
	databaseID := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	findings, err := s.snapshots.CheckCoverage(ctx, databaseID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, findings)
}
