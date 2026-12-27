// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/dumps"
	"github.com/networkini/findiff/backend/internal/store"
)

func (s *Server) SetDumpService(d *dumps.Service) { s.dumps = d }

// maxUploadBytes bounds an uploaded dump (FINDIFF_MAX_UPLOAD_GB, default 10).
func maxUploadBytes() int64 {
	if v, err := strconv.ParseFloat(os.Getenv("FINDIFF_MAX_UPLOAD_GB"), 64); err == nil && v > 0 {
		return int64(v * (1 << 30))
	}
	return 10 << 30
}

func (s *Server) dumpsReady(w http.ResponseWriter) bool {
	if s.dumps == nil {
		writeError(w, http.StatusServiceUnavailable, "dump service is not available")
		return false
	}
	return true
}

func actorName(r *http.Request) string {
	if u, ok := currentUser(r); ok {
		return u.Username
	}
	return ""
}

// ---- jobs ---------------------------------------------------------------------

func (s *Server) handleListDumpJobs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	jobs, err := s.store.ListDumpJobs(r.Context(), r.URL.Query().Get("database_id"), r.URL.Query().Get("kind"), r.URL.Query().Get("schedule_id"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

func (s *Server) handleGetDumpJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.store.GetDumpJob(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if job == nil {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleDumpJobLogs(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	logs, err := s.store.ListDumpLogs(r.Context(), chi.URLParam(r, "id"), after, 2000)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

// handleDumpJobEvents streams a job's progress and log lines (Server-Sent
// Events). It first replays stored log lines after the client's last seen
// sequence number (Last-Event-ID or ?after=), then follows live events, so a
// reconnecting browser never loses or repeats a line.
func (s *Server) handleDumpJobEvents(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	id := chi.URLParam(r, "id")
	job, err := s.store.GetDumpJob(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if job == nil {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported by this connection")
		return
	}

	last, _ := strconv.Atoi(r.URL.Query().Get("after"))
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			last = n
		}
	}

	// Subscribe before reading the store so nothing falls in the gap between the two.
	events, unsubscribe := s.dumps.Broker.Subscribe(id)
	// A closure, so the subscription replaced below (after a dropped one) is the one released.
	defer func() { unsubscribe() }()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	send := func(event string, seq int, v any) {
		b, _ := json.Marshal(v)
		if seq > 0 {
			fmt.Fprintf(w, "id: %d\n", seq)
		}
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		flusher.Flush()
	}
	replay := func() {
		for {
			logs, err := s.store.ListDumpLogs(r.Context(), id, last, 1000)
			if err != nil || len(logs) == 0 {
				return
			}
			for _, l := range logs {
				send("log", l.Seq, l)
				last = l.Seq
			}
		}
	}

	replay()
	cur, _ := s.store.GetDumpJob(r.Context(), id)
	if cur != nil {
		send("job", 0, cur)
		if cur.Status != store.DumpQueued && cur.Status != store.DumpRunning {
			send("done", 0, map[string]any{"status": cur.Status, "error": cur.Error, "job": cur})
			return
		}
	}

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		case ev, open := <-events:
			if !open {
				// We were too slow and got dropped: catch up from the store, then resubscribe.
				replay()
				events, unsubscribe = s.dumps.Broker.Subscribe(id)
				replay()
				continue
			}
			switch ev.Type {
			case "log":
				if ev.Log.Seq > last {
					send("log", ev.Log.Seq, ev.Log)
					last = ev.Log.Seq
				}
			case "progress":
				send("progress", 0, ev.Progress)
			case "status":
				send("status", 0, map[string]string{"status": ev.Status})
			case "done":
				replay() // any log line published just before "done"
				send("done", 0, map[string]any{"status": ev.Status, "error": ev.Error, "job": ev.Job})
				return
			}
		}
	}
}

func (s *Server) handleCancelDumpJob(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	if !s.dumps.Cancel(chi.URLParam(r, "id")) {
		writeError(w, http.StatusConflict, "job is not running")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "cancelling"})
}

func (s *Server) handleDeleteDumpJob(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	if err := s.dumps.DeleteJob(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func dumpFileName(job *store.DumpJob) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, job.DatabaseName)
	if name == "" {
		name = "dump"
	}
	when := job.CreatedAt.UTC().Format("20060102-150405")
	return fmt.Sprintf("%s-%s.fdump", name, when)
}

func streamDump(w http.ResponseWriter, rc io.ReadCloser, job *store.DumpJob) {
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+dumpFileName(job)+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, rc)
}

func (s *Server) handleDownloadDump(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	rc, job, err := s.dumps.OpenDownload(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	streamDump(w, rc, job)
}

// ---- start export / import / upload -----------------------------------------------

func (s *Server) handleStartExport(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req struct {
		Tables       []string                `json:"tables"`
		Anonymize    *dumps.AnonymizeOptions `json:"anonymize"`
		Destinations []string                `json:"destinations"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	id, err := s.dumps.StartExport(r.Context(), dumps.ExportRequest{DatabaseID: chi.URLParam(r, "id"), Options: dumps.ExportOptions{Tables: req.Tables, Anonymize: req.Anonymize, Destinations: req.Destinations}, CreatedBy: actorName(r)})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": id})
}

type startImportRequest struct {
	SourceJobID       string   `json:"source_job_id"`
	Mode              string   `json:"mode"`
	DryRun            bool     `json:"dry_run"`
	Tables            []string `json:"tables"`
	SkipMissingTables bool     `json:"skip_missing_tables"`
	CreateMissing     bool     `json:"create_missing"`
	// ConfirmName must equal the target database's name for a real replace: the
	// operation deletes every row of the loaded tables, so it needs a deliberate act.
	ConfirmName string `json:"confirm_name"`
}

func (s *Server) handleStartImport(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req startImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	targetID := chi.URLParam(r, "id")
	target, err := s.store.GetMonitoredDatabase(r.Context(), targetID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	if req.Mode == dumps.ModeReplace && !req.DryRun && req.ConfirmName != target.Name {
		writeError(w, http.StatusBadRequest, "replace deletes existing rows: confirm_name must equal the database name")
		return
	}
	id, err := s.dumps.StartImport(r.Context(), dumps.ImportRequest{
		TargetDatabaseID: targetID, SourceJobID: req.SourceJobID, CreatedBy: actorName(r),
		Options: dumps.ImportOptions{Mode: req.Mode, DryRun: req.DryRun, Tables: req.Tables, SkipMissingTables: req.SkipMissingTables, CreateMissing: req.CreateMissing},
	})
	switch {
	case errors.Is(err, dumps.ErrImportBusy):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, dumps.ErrImportDisabled):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeJSON(w, http.StatusAccepted, map[string]string{"job_id": id})
	}
}

// handleUploadDump accepts the dump file itself as the request body.
func (s *Server) handleUploadDump(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	body := http.MaxBytesReader(w, r.Body, maxUploadBytes())
	id, err := s.dumps.Upload(r.Context(), body, actorName(r))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "dump exceeds the upload limit")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"job_id": id})
}

// ---- import connection -----------------------------------------------------------

func (s *Server) handleGetImportConnection(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	db, err := s.store.GetMonitoredDatabase(r.Context(), id)
	if err != nil || db == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	enc, err := s.store.GetImportConnection(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": enc != "", "engine_supported": registry.CanImport(db.EngineType)})
}

// handleSetImportConnection stores (or clears) the write connection. It is
// tested before saving so a typo does not silently disable imports later.
func (s *Server) handleSetImportConnection(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	db, err := s.store.GetMonitoredDatabase(r.Context(), id)
	if err != nil || db == nil {
		writeError(w, http.StatusNotFound, "database not found")
		return
	}
	var req struct {
		ConnectionString string `json:"connection_string"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.ConnectionString == "" { // disable
		if err := s.store.SetImportConnection(r.Context(), id, ""); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	if !registry.CanImport(db.EngineType) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("importing into %s is not supported yet", db.EngineType))
		return
	}
	resolved, err := s.box.DecryptConnectionPlain(req.ConnectionString)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	wr, err := registry.NewWriter(db.EngineType, resolved)
	if err == nil {
		defer wr.Close()
		_, err = wr.GetMetadata(ctx)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not connect with this write connection: "+err.Error())
		return
	}
	enc, err := s.box.Encrypt(req.ConnectionString)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encrypt connection string")
		return
	}
	if err := s.store.SetImportConnection(r.Context(), id, enc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true})
}

// ---- schedules ----------------------------------------------------------------------

type scheduleRequest struct {
	Name             string          `json:"name"`
	Kind             string          `json:"kind"`
	DatabaseID       string          `json:"database_id"`
	SourceDatabaseID string          `json:"source_database_id"`
	Options          json.RawMessage `json:"options"`
	IntervalMinutes  int             `json:"interval_minutes"`
	KeepLast         int             `json:"keep_last"`
	Enabled          bool            `json:"enabled"`
	ConfirmName      string          `json:"confirm_name"`
	FirstRunAt       *time.Time      `json:"first_run_at"` // empty = one interval from now
}

func (req scheduleRequest) toSchedule() store.DumpSchedule {
	opts := string(req.Options)
	if opts == "" || opts == "null" {
		opts = "{}"
	}
	return store.DumpSchedule{Name: req.Name, Kind: req.Kind, DatabaseID: req.DatabaseID, SourceDatabaseID: req.SourceDatabaseID, OptionsJSON: opts, IntervalMinutes: req.IntervalMinutes, KeepLast: req.KeepLast, Enabled: req.Enabled}
}

func (s *Server) handleListDumpSchedules(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListDumpSchedules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// checkScheduleConfirm requires typing the target database's name for a
// scheduled replace import, the same deliberate act a manual one needs.
func (s *Server) checkScheduleConfirm(ctx context.Context, d store.DumpSchedule, confirm string) string {
	if d.Kind != store.DumpKindImport {
		return ""
	}
	var o dumps.ImportOptions
	_ = json.Unmarshal([]byte(d.OptionsJSON), &o)
	if o.Mode != dumps.ModeReplace {
		return ""
	}
	if t, _ := s.store.GetMonitoredDatabase(ctx, d.DatabaseID); t != nil && confirm != t.Name {
		return "a scheduled replace deletes existing rows: confirm_name must equal the target database name"
	}
	return ""
}

func (s *Server) handleCreateDumpSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req scheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	d := req.toSchedule()
	if err := s.dumps.ValidateSchedule(r.Context(), d); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if msg := s.checkScheduleConfirm(r.Context(), d, req.ConfirmName); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if req.FirstRunAt != nil {
		if !req.FirstRunAt.After(time.Now()) {
			writeError(w, http.StatusBadRequest, "the first run must be in the future")
			return
		}
		d.NextRunAt = req.FirstRunAt.UTC()
	}
	d.CreatedBy = actorName(r)
	id, err := s.store.CreateDumpSchedule(r.Context(), d)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) handleUpdateDumpSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	cur, err := s.store.GetDumpSchedule(r.Context(), chi.URLParam(r, "id"))
	if err != nil || cur == nil {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	var req scheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	d := req.toSchedule()
	// The kind and databases of an existing schedule do not change; make a new one for that.
	d.ID, d.Kind, d.DatabaseID, d.SourceDatabaseID = cur.ID, cur.Kind, cur.DatabaseID, cur.SourceDatabaseID
	if err := s.dumps.ValidateSchedule(r.Context(), d); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if msg := s.checkScheduleConfirm(r.Context(), d, req.ConfirmName); msg != "" {
		// Editing the name/interval of an already confirmed schedule needs no new confirmation.
		var oldO, newO dumps.ImportOptions
		_ = json.Unmarshal([]byte(cur.OptionsJSON), &oldO)
		_ = json.Unmarshal([]byte(d.OptionsJSON), &newO)
		if oldO.Mode != dumps.ModeReplace || newO.Mode != dumps.ModeReplace {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
	}
	if err := s.store.UpdateDumpSchedule(r.Context(), d); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteDumpSchedule(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteDumpSchedule(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunDumpScheduleNow(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	id, err := s.dumps.RunScheduleNow(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": id})
}

// ---- shares -------------------------------------------------------------------------------

func publicBaseURL(r *http.Request) string {
	if v := strings.TrimRight(os.Getenv("FINDIFF_PUBLIC_URL"), "/"); v != "" {
		return v
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	var req struct {
		TTLHours       float64 `json:"ttl_hours"`
		MaxDownloads   int     `json:"max_downloads"`
		RecipientEmail string  `json:"recipient_email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	created, err := s.dumps.CreateShare(r.Context(), dumps.ShareRequest{
		JobID: chi.URLParam(r, "id"), CreatedBy: actorName(r),
		TTL: time.Duration(req.TTLHours * float64(time.Hour)), MaxDownloads: req.MaxDownloads,
		RecipientEmail: req.RecipientEmail, PublicURL: publicBaseURL(r),
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleListShares(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListDumpShares(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleRevokeShare(w http.ResponseWriter, r *http.Request) {
	if err := s.store.RevokeDumpShare(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- public (unauthenticated) share endpoints ------------------------------------------

func (s *Server) auditShareDownload(r *http.Request, sh *store.DumpShare, status int) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	params, _ := json.Marshal(map[string]string{"share": sh.ID, "job": sh.JobID, "recipient": sh.RecipientEmail, "remote": r.RemoteAddr})
	_ = s.store.InsertAuditEntry(ctx, store.AuditEntry{
		ActorName: "share-link", Method: http.MethodPost, Route: "/api/shared/{token}/download", Params: string(params), Status: status,
	})
}

func (s *Server) handleSharedInfo(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	info, err := s.dumps.ShareInfo(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		writeError(w, http.StatusNotFound, "this link is not available")
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleSharedCode(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	if err := s.dumps.SendShareCode(r.Context(), chi.URLParam(r, "token")); err != nil {
		if errors.Is(err, dumps.ErrShareUnavailable) {
			writeError(w, http.StatusNotFound, "this link is not available")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

// handleSharedDownload takes the code in the body (a form post, so the browser
// downloads the file directly) rather than the URL, which would put it in logs.
func (s *Server) handleSharedDownload(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	code := ""
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var b struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		code = b.Code
	} else if err := r.ParseForm(); err == nil {
		code = r.PostForm.Get("code")
	}

	sh, err := s.dumps.AuthorizeShareDownload(r.Context(), chi.URLParam(r, "token"), code)
	switch {
	case errors.Is(err, dumps.ErrShareUnavailable):
		writeError(w, http.StatusNotFound, "this link is not available")
		return
	case errors.Is(err, dumps.ErrCodeRequired), errors.Is(err, dumps.ErrCodeInvalid):
		writeError(w, http.StatusForbidden, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not authorize the download")
		return
	}
	rc, job, err := s.dumps.OpenDownload(r.Context(), sh.JobID)
	if err != nil {
		writeError(w, http.StatusNotFound, "this link is not available")
		return
	}
	s.auditShareDownload(r, sh, http.StatusOK)
	streamDump(w, rc, job)
}

// handleSharedAuthorize checks the link and code (consuming one download) and
// returns a short-lived, single-use URL the browser then downloads natively.
func (s *Server) handleSharedAuthorize(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var b struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	token := chi.URLParam(r, "token")

	sh, err := s.dumps.AuthorizeShareDownload(r.Context(), token, b.Code)
	switch {
	case errors.Is(err, dumps.ErrShareUnavailable):
		writeError(w, http.StatusNotFound, "this link is not available")
		return
	case errors.Is(err, dumps.ErrCodeRequired), errors.Is(err, dumps.ErrCodeInvalid):
		writeError(w, http.StatusForbidden, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not authorize the download")
		return
	}
	ticket, err := s.dumps.IssueDownloadTicket(sh.ID, sh.JobID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not prepare the download")
		return
	}
	s.auditShareDownload(r, sh, http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]string{"url": "/api/shared/" + token + "/file?ticket=" + ticket})
}

func (s *Server) handleSharedFile(w http.ResponseWriter, r *http.Request) {
	if !s.dumpsReady(w) {
		return
	}
	jobID, _, ok := s.dumps.RedeemDownloadTicket(chi.URLParam(r, "token"), r.URL.Query().Get("ticket"))
	if !ok {
		writeError(w, http.StatusNotFound, "this download link has expired; go back and try again")
		return
	}
	rc, job, err := s.dumps.OpenDownload(r.Context(), jobID)
	if err != nil {
		writeError(w, http.StatusNotFound, "this link is not available")
		return
	}
	streamDump(w, rc, job)
}
