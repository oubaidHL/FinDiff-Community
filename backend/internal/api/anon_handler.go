// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/dumps"
	"github.com/networkini/findiff/backend/internal/store"
)

// anonTemplateView is a template as the UI sees it. Built-in ones are read-only.
type anonTemplateView struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Rules       []dumps.Rule `json:"rules"`
	Builtin     bool         `json:"builtin"`
	CreatedBy   string       `json:"created_by,omitempty"`
}

type anonTemplateRequest struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Rules       []dumps.Rule `json:"rules"`
}

func (req *anonTemplateRequest) validate() string {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 80 {
		return "give the template a name of up to 80 characters"
	}
	if len(req.Description) > 500 {
		return "the description is limited to 500 characters"
	}
	if len(req.Rules) == 0 {
		return "a template needs at least one rule"
	}
	if err := dumps.ValidateRules(req.Rules); err != nil {
		return err.Error()
	}
	return ""
}

func (s *Server) handleListAnonTemplates(w http.ResponseWriter, r *http.Request) {
	out := make([]anonTemplateView, 0)
	for _, b := range dumps.BuiltinTemplates() {
		out = append(out, anonTemplateView{ID: b.ID, Name: b.Name, Description: b.Description, Rules: b.Rules, Builtin: true})
	}
	list, err := s.store.ListAnonTemplates(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, t := range list {
		out = append(out, toAnonView(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": out, "fake_kinds": dumps.FakeKinds()})
}

func toAnonView(t store.AnonTemplate) anonTemplateView {
	v := anonTemplateView{ID: t.ID, Name: t.Name, Description: t.Description, CreatedBy: t.CreatedBy, Rules: []dumps.Rule{}}
	_ = json.Unmarshal([]byte(t.RulesJSON), &v.Rules)
	return v
}

func (s *Server) handleCreateAnonTemplate(w http.ResponseWriter, r *http.Request) {
	var req anonTemplateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if msg := req.validate(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	rules, _ := json.Marshal(req.Rules)
	id, err := s.store.CreateAnonTemplate(r.Context(), store.AnonTemplate{Name: req.Name, Description: req.Description, RulesJSON: string(rules), CreatedBy: actorName(r)})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) handleUpdateAnonTemplate(w http.ResponseWriter, r *http.Request) {
	cur, err := s.store.GetAnonTemplate(r.Context(), chi.URLParam(r, "id"))
	if err != nil || cur == nil {
		writeError(w, http.StatusNotFound, "template not found (built-in templates cannot be edited: copy one)")
		return
	}
	var req anonTemplateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if msg := req.validate(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	rules, _ := json.Marshal(req.Rules)
	cur.Name, cur.Description, cur.RulesJSON = req.Name, req.Description, string(rules)
	if err := s.store.UpdateAnonTemplate(r.Context(), *cur); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteAnonTemplate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	// A schedule that points at a deleted template would fail every run: say so instead.
	scheds, err := s.store.ListDumpSchedules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, sc := range scheds {
		var o dumps.ExportOptions
		if json.Unmarshal([]byte(sc.OptionsJSON), &o) == nil && o.Anonymize != nil && o.Anonymize.TemplateID == id {
			writeError(w, http.StatusConflict, "the schedule \""+sc.Name+"\" uses this template: change or delete it first")
			return
		}
	}
	if err := s.store.DeleteAnonTemplate(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAnonymizePlan(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req struct {
		Tables    []string                `json:"tables"`
		Anonymize *dumps.AnonymizeOptions `json:"anonymize"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Anonymize == nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	plan, err := s.dumps.PlanAnonymize(r.Context(), chi.URLParam(r, "id"), req.Tables, req.Anonymize)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) handleAnonymizePreview(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req struct {
		Table     string                  `json:"table"`
		Anonymize *dumps.AnonymizeOptions `json:"anonymize"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Anonymize == nil || req.Table == "" {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	p, err := s.dumps.PreviewAnonymize(r.Context(), chi.URLParam(r, "id"), req.Table, req.Anonymize)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}
