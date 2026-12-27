// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/retention"
	"github.com/networkini/findiff/backend/internal/store"
)

// --- Webhook channels ---

func (s *Server) handleListWebhookChannels(w http.ResponseWriter, r *http.Request) {
	channels, err := s.notify.LoadChannels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Never send stored secrets back to the client.
	for i := range channels {
		channels[i].SMTPPasswordEncrypted = ""
		channels[i].APIKeyEncrypted = ""
	}
	writeJSON(w, http.StatusOK, channels)
}

func (s *Server) handleSaveWebhookChannels(w http.ResponseWriter, r *http.Request) {
	var channels []notify.ChannelConfig
	if err := json.NewDecoder(r.Body).Decode(&channels); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	existing, _ := s.notify.LoadChannels(r.Context())
	existingByID := make(map[string]notify.ChannelConfig, len(existing))
	for _, c := range existing {
		existingByID[c.ID] = c
	}

	for i := range channels {
		if err := s.protectChannelSecrets(&channels[i], existingByID); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if err := s.notify.SaveChannels(r.Context(), channels); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleTestWebhookChannel sends one test payload to the channel config in
// the request body — a draft the user is editing in Settings, not yet saved
// — so it must never be persisted, only sent.
func (s *Server) handleTestWebhookChannel(w http.ResponseWriter, r *http.Request) {
	var channel notify.ChannelConfig
	if err := json.NewDecoder(r.Body).Decode(&channel); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// A draft being tested may rely on a secret already saved for this channel
	// (the UI never receives stored secrets back), so fall back to it.
	existing, _ := s.notify.LoadChannels(r.Context())
	existingByID := make(map[string]notify.ChannelConfig, len(existing))
	for _, c := range existing {
		existingByID[c.ID] = c
	}
	if err := s.protectChannelSecrets(&channel, existingByID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	testPayload := notify.Payload{
		Event:       "FINDIFF_CONFIG_CHANGED",
		Environment: "Test",
		Category:    "Test Category",
		TableLabel:  "Test Table",
		TableRaw:    "test_table",
		ChangeType:  "UPDATE",
		Changes:     []notify.ChangeField{{ColumnLabel: "Test Column", OldValue: "old", NewValue: "new"}},
		Timestamp:   time.Now(),
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	if err := s.notify.SendTest(ctx, channel, testPayload); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// protectChannelSecrets encrypts secrets the UI submitted in plaintext and
// restores the stored ones when the UI sent nothing (it is never given stored
// secrets back, so an empty field means "unchanged", not "clear").
func (s *Server) protectChannelSecrets(c *notify.ChannelConfig, existing map[string]notify.ChannelConfig) error {
	prev, hadPrev := existing[c.ID]
	// A stored secret goes only to the server it was entered for.
	if hadPrev && c.SMTPPasswordEncrypted == "" && prev.SMTPPasswordEncrypted != "" && c.SMTPHost != "" && (c.SMTPHost != prev.SMTPHost || c.SMTPPort != prev.SMTPPort) {
		return errors.New("the mail server changed: enter its password again")
	}
	usesKey := c.Type == "pagerduty" || c.Type == "opsgenie"
	if hadPrev && usesKey && c.APIKeyEncrypted == "" && prev.APIKeyEncrypted != "" && (c.Type != prev.Type || c.EndpointURL != prev.EndpointURL) {
		return errors.New("the alert service or its address changed: enter the API key again")
	}

	switch {
	case c.SMTPPasswordEncrypted == "" && hadPrev:
		c.SMTPPasswordEncrypted = prev.SMTPPasswordEncrypted
	case c.SMTPPasswordEncrypted != "":
		enc, err := s.box.Encrypt(c.SMTPPasswordEncrypted)
		if err != nil {
			return fmt.Errorf("failed to encrypt SMTP password")
		}
		c.SMTPPasswordEncrypted = enc
	}

	switch {
	case c.APIKeyEncrypted == "" && hadPrev:
		c.APIKeyEncrypted = prev.APIKeyEncrypted
	case c.APIKeyEncrypted != "":
		enc, err := s.box.Encrypt(c.APIKeyEncrypted)
		if err != nil {
			return fmt.Errorf("failed to encrypt API key")
		}
		c.APIKeyEncrypted = enc
	}
	return nil
}

// --- Alert rules and digests ---

func (s *Server) handleListAlertRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.notify.LoadRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) handleSaveAlertRules(w http.ResponseWriter, r *http.Request) {
	var rules []notify.AlertRule
	if err := json.NewDecoder(r.Body).Decode(&rules); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	for i := range rules {
		if rules[i].ID == "" {
			rules[i].ID = store.NewID()
		}
		if strings.TrimSpace(rules[i].Name) == "" {
			writeError(w, http.StatusBadRequest, "every rule needs a name")
			return
		}
	}
	if err := s.notify.SaveRules(r.Context(), rules); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleFlushDigests sends every digest channel its queued alerts now,
// instead of waiting for the daily run.
func (s *Server) handleFlushDigests(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	n, err := s.notify.FlushDigests(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	pending, _ := s.store.CountDigestItems(ctx)
	writeJSON(w, http.StatusOK, map[string]int{"delivered": n, "pending": pending})
}

// --- Retention ---

type retentionSettingsResponse struct {
	RetentionDays     int    `json:"retention_days"`
	ExportBeforePrune bool   `json:"export_before_prune"`
	ExportDir         string `json:"export_dir"`
}

func (s *Server) handleGetRetentionSettings(w http.ResponseWriter, r *http.Request) {
	days, err := retention.RetentionDays(r.Context(), s.store)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	dir, _, err := s.store.GetSetting(r.Context(), retention.SettingsKeyExportDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, retentionSettingsResponse{
		RetentionDays:     days,
		ExportBeforePrune: retention.ExportEnabled(r.Context(), s.store),
		ExportDir:         retention.ExportDirSetting(s.store, dir),
	})
}

func (s *Server) handleListRetentionArchives(w http.ResponseWriter, r *http.Request) {
	list, err := retention.ListArchives(r.Context(), s.store)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleDownloadRetentionArchive(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	f, err := retention.OpenArchive(r.Context(), s.store, name)
	if err != nil {
		writeError(w, http.StatusNotFound, "archive not found")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = io.Copy(w, f)
}

func (s *Server) handleSaveRetentionSettings(w http.ResponseWriter, r *http.Request) {
	var req retentionSettingsResponse
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := s.store.SetSetting(r.Context(), retention.SettingsKeyRetentionDays, strconv.Itoa(req.RetentionDays)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	exportVal := "false"
	if req.ExportBeforePrune {
		exportVal = "true"
	}
	if err := s.store.SetSetting(r.Context(), retention.SettingsKeyExportBeforePrune, exportVal); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.ExportDir != "" {
		if err := s.store.SetSetting(r.Context(), retention.SettingsKeyExportDir, retention.ExportDirSetting(s.store, req.ExportDir)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleTriggerRetentionNow(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	result, err := s.scheduler.TriggerRetentionNow(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// --- AI provider settings ---

type aiSettingsResponse struct {
	Provider          string `json:"provider"`
	BaseURL           string `json:"base_url"`
	Model             string `json:"model"`
	Enabled           bool   `json:"enabled"`
	HasKey            bool   `json:"has_key"`
	ChatRetentionDays int    `json:"chat_retention_days"`
	MaxUploadMB       int    `json:"max_upload_mb"`
}

func (s *Server) handleGetAISettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.ai.LoadProviderConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	retentionDays, err := s.ai.ChatRetentionDays(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	maxUploadBytes, err := s.ai.MaxUploadBytes(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, aiSettingsResponse{
		Provider:          cfg.Provider,
		BaseURL:           cfg.BaseURL,
		Model:             cfg.Model,
		Enabled:           cfg.Enabled,
		HasKey:            cfg.APIKeyEncrypted != "",
		ChatRetentionDays: retentionDays,
		MaxUploadMB:       int(maxUploadBytes / (1024 * 1024)),
	})
}

type saveAISettingsRequest struct {
	Provider          string `json:"provider"`
	BaseURL           string `json:"base_url"`
	Model             string `json:"model"`
	Enabled           bool   `json:"enabled"`
	APIKey            string `json:"api_key"`
	ChatRetentionDays int    `json:"chat_retention_days"`
	MaxUploadMB       int    `json:"max_upload_mb"`
}

func (s *Server) handleSaveAISettings(w http.ResponseWriter, r *http.Request) {
	var req saveAISettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	cfg := ai.ProviderConfig{
		Provider: req.Provider,
		BaseURL:  req.BaseURL,
		Model:    req.Model,
		Enabled:  req.Enabled,
	}
	if err := s.ai.SaveProviderConfig(r.Context(), cfg, req.APIKey); errors.Is(err, ai.ErrKeyNeeded) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if req.ChatRetentionDays > 0 {
		if err := s.store.SetSetting(r.Context(), ai.SettingsKeyChatRetention, strconv.Itoa(req.ChatRetentionDays)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if req.MaxUploadMB > 0 {
		if err := s.store.SetSetting(r.Context(), ai.SettingsKeyMaxUploadMB, strconv.Itoa(req.MaxUploadMB)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
