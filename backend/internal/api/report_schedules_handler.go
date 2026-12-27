// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/reportsched"
	"github.com/networkini/findiff/backend/internal/store"
)

func (s *Server) SetReportScheduler(r *reportsched.Service) { s.reports = r }

type reportScheduleRequest struct {
	Name       string   `json:"name"`
	DatabaseID string   `json:"database_id"`
	Frequency  string   `json:"frequency"`
	Weekday    int      `json:"weekday"`
	DayOfMonth int      `json:"day_of_month"`
	HourUTC    int      `json:"hour_utc"`
	Recipients []string `json:"recipients"`
	Enabled    bool     `json:"enabled"`
}

func (r reportScheduleRequest) toSchedule() store.ReportSchedule {
	return store.ReportSchedule{Name: r.Name, DatabaseID: r.DatabaseID, Frequency: r.Frequency, Weekday: r.Weekday, DayOfMonth: r.DayOfMonth, HourUTC: r.HourUTC, Recipients: r.Recipients, Enabled: r.Enabled}
}

func (s *Server) handleListReportSchedules(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListReportSchedules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateReportSchedule(w http.ResponseWriter, r *http.Request) {
	var req reportScheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	sc := req.toSchedule()
	rec, err := s.reports.Validate(r.Context(), sc)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sc.Recipients = rec
	sc.NextRunAt = reportsched.FirstRun(sc, time.Now())
	sc.CreatedBy = actorName(r)
	id, err := s.store.CreateReportSchedule(r.Context(), sc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) handleUpdateReportSchedule(w http.ResponseWriter, r *http.Request) {
	cur, err := s.store.GetReportSchedule(r.Context(), chi.URLParam(r, "id"))
	if err != nil || cur == nil {
		writeError(w, http.StatusNotFound, "report schedule not found")
		return
	}
	var req reportScheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	sc := req.toSchedule()
	sc.ID = cur.ID
	sc.DatabaseID = cur.DatabaseID // to report on another database, create another schedule
	rec, err := s.reports.Validate(r.Context(), sc)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sc.Recipients = rec
	sc.NextRunAt = reportsched.FirstRun(sc, time.Now())
	if err := s.store.UpdateReportSchedule(r.Context(), sc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteReportSchedule(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteReportSchedule(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunReportScheduleNow(w http.ResponseWriter, r *http.Request) {
	if err := s.reports.RunNow(r.Context(), chi.URLParam(r, "id"), time.Now()); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
}
