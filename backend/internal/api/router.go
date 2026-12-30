// SPDX-License-Identifier: AGPL-3.0-only

// Package api wires FinDiff's REST surface together: chi router, auth
// gating, and the handlers backing the frontend's Database Setup, Schema
// Manager, and System Health pages built so far.
package api

import (
	"net/http"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/api/ws"
	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/dailysummary"
	"github.com/networkini/findiff/backend/internal/diffengine"
	"github.com/networkini/findiff/backend/internal/dumps"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/quality"
	"github.com/networkini/findiff/backend/internal/reportsched"
	"github.com/networkini/findiff/backend/internal/scheduler"
	"github.com/networkini/findiff/backend/internal/sso"
	"github.com/networkini/findiff/backend/internal/statswatch"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
	"github.com/networkini/findiff/backend/internal/updatecheck"
	"github.com/networkini/findiff/backend/internal/webui"
)

type Server struct {
	store      *store.Store
	box        *crypto.Box
	auth       *auth.Service
	telemetry  *telemetry.Recorder
	snapshots  *diffengine.Service
	scheduler  *scheduler.Scheduler
	notify     *notify.Dispatcher
	ai         *ai.Service
	hub        *ws.Hub
	limiter    *auth.LoginLimiter
	challenges *auth.Challenges

	summary *dailysummary.Service
	dumps   *dumps.Service
	updates *updatecheck.Checker
	reports *reportsched.Service
	quality *quality.Service
	stats   *statswatch.Service
	ssoCfg  *sso.Store
	ssoFlow *sso.Flow

	tableLists sync.Map // see checkTable

	metricsToken string
	httpCount    *httpCounter
}

func NewServer(s *store.Store, box *crypto.Box, authSvc *auth.Service, rec *telemetry.Recorder, snapshots *diffengine.Service, sched *scheduler.Scheduler, dispatcher *notify.Dispatcher, aiSvc *ai.Service, hub *ws.Hub) *Server {
	return &Server{store: s, box: box, auth: authSvc, telemetry: rec, snapshots: snapshots, scheduler: sched, notify: dispatcher, ai: aiSvc, hub: hub, limiter: auth.NewLoginLimiter(), challenges: auth.NewChallenges(), httpCount: newHTTPCounter()}
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(requestLogger())
	r.Use(middleware.Recoverer)
	r.Use(s.httpCount.middleware)
	r.Use(securityHeaders)
	r.Use(refuseOtherSites)
	r.Use(limitBody)

	r.Get("/api/health", s.handleHealth)
	r.Get("/api/livez", s.handleLive)
	r.Get("/api/readyz", s.handleReady)
	r.Get("/api/metrics", s.handleMetrics)
	r.Post("/api/auth/login", s.handleLogin)
	r.Post("/api/auth/login/2fa", s.handleLogin2FA)

	// Single sign-on (OpenID Connect). Browser redirects, so these are GETs and unauthenticated.
	r.Get("/api/auth/oidc/config", s.handleSSOPublicConfig)
	r.Get("/api/auth/oidc/login", s.handleSSOLogin)
	r.Get("/api/auth/oidc/callback", s.handleSSOCallback)

	// Dump share links are opened by people without a FinDiff account. The
	// unguessable token is the credential; a mailed code can be required on top.
	r.Get("/api/shared/{token}", s.handleSharedInfo)
	r.Post("/api/shared/{token}/code", s.handleSharedCode)
	r.Post("/api/shared/{token}/download", s.handleSharedDownload)
	r.Post("/api/shared/{token}/authorize", s.handleSharedAuthorize)
	r.Get("/api/shared/{token}/file", s.handleSharedFile)

	r.Group(func(r chi.Router) {
		r.Use(s.auth.Middleware)
		r.Use(s.loadUser)
		r.Use(s.auditMiddleware)

		// --- any authenticated user (viewer and up): read stored history, use the Copilot ---
		r.Post("/api/auth/logout", s.handleLogout)
		r.Get("/api/auth/me", s.handleMe)
		r.Post("/api/auth/change-password", s.handleChangePassword)
		r.Post("/api/auth/2fa/setup", s.handle2FASetup)
		r.Post("/api/auth/2fa/enable", s.handle2FAEnable)
		r.Post("/api/auth/2fa/disable", s.handle2FADisable)

		r.Get("/api/dashboard", s.handleDashboard)
		r.Get("/api/version", s.handleVersion)
		r.Get("/api/databases", s.handleListDatabases)
		r.Get("/api/databases/{id}/readonly-role-sql", s.handleReadOnlyRoleSQL)
		r.Get("/api/databases/{id}/scan-footprint", s.handleScanFootprint)
		r.Get("/api/databases/{id}/table-mappings", s.handleListTableMappings)
		r.Get("/api/table-mappings/{tableMappingId}/column-mappings", s.handleListColumnMappings)
		r.Get("/api/databases/{id}/groups", s.handleListTableGroups)
		r.Get("/api/databases/{id}/diff-events", s.handleListDiffEvents)
		r.Get("/api/databases/{id}/diff-events/export", s.handleExportDiffEvents)
		r.Get("/api/databases/{id}/schema-changes", s.handleListSchemaChanges)
		r.Get("/api/diff-events/{id}/comments", s.handleListEventComments)
		r.Get("/api/users/assignable", s.handleAssignableUsers)
		r.Get("/api/databases/{id}/anomalies", s.handleListAnomalies)
		r.Get("/api/databases/{id}/quality-rules", s.handleListQualityRules)
		r.Get("/api/databases/{id}/statistics", s.handleGetStatistics)
		r.Get("/api/databases/{id}/statistics/parts", s.handleGetStatisticsParts)
		r.Get("/api/drift-watches", s.handleListDriftWatches)
		r.Get("/api/reports/compliance", s.handleComplianceReport)
		r.Get("/api/expected-changes", s.handleListExpectedChanges)
		r.Get("/api/system-events", s.handleListSystemEvents)
		r.Get("/api/ws/diff-events", s.hub.ServeHTTP)

		r.Get("/api/ai/conversations", s.handleListAIConversations)
		r.Post("/api/ai/conversations", s.handleCreateAIConversation)
		r.Get("/api/ai/conversations/{id}", s.handleGetAIConversation)
		r.Put("/api/ai/conversations/{id}", s.handleRenameAIConversation)
		r.Delete("/api/ai/conversations/{id}", s.handleDeleteAIConversation)
		r.Post("/api/ai/conversations/{id}/messages", s.handleSendAIMessage)
		r.Post("/api/ai/conversations/{id}/attachments", s.handleUploadAIAttachment)

		// --- editor and up: change configuration, or run queries against monitored databases ---
		r.Group(func(r chi.Router) {
			r.Use(s.requireRole(auth.RoleEditor))

			r.Post("/api/databases/{id}/test-connection", s.handleTestConnection)
			r.Get("/api/databases/{id}/metadata", s.handleScanMetadata)
			r.Post("/api/databases/{id}/snapshot", s.handleTriggerSnapshot)

			r.Put("/api/databases/{id}/table-mappings/{tableName}", s.handleUpsertTableMapping)
			r.Get("/api/notices/unticked-columns", s.handleGetUntickedNotice)
			r.Delete("/api/notices/unticked-columns", s.handleDismissUntickedNotice)
			r.Put("/api/table-mappings/{tableMappingId}/scan-settings", s.handleUpdateScanSettings)
			r.Put("/api/table-mappings/{tableMappingId}/column-mappings/{columnName}", s.handleUpsertColumnMapping)

			r.Post("/api/databases/{id}/groups", s.handleCreateTableGroup)
			r.Put("/api/groups/{groupId}", s.handleUpdateTableGroup)
			r.Delete("/api/groups/{groupId}", s.handleDeleteTableGroup)
			r.Get("/api/databases/{id}/suggest-groups", s.handleSuggestTableGroups)

			r.Post("/api/expected-changes", s.handleCreateExpectedChange)
			r.Delete("/api/expected-changes/{id}", s.handleDeleteExpectedChange)

			r.Get("/api/databases/{id}/mapping-template", s.handleExportMappingTemplate)
			r.Post("/api/databases/{id}/mapping-template", s.handleImportMappingTemplate)

			r.Put("/api/diff-events/{id}/review", s.handleReviewEvent)
			r.Post("/api/diff-events/acknowledge", s.handleAcknowledgeEvents)
			r.Post("/api/diff-events/{id}/comments", s.handleAddEventComment)
			r.Get("/api/drift", s.handleDriftCompare)
			r.Post("/api/drift-watches/{id}/run", s.handleRunDriftWatch)
			r.Post("/api/databases/{id}/ai/auto-profile", s.handleAIAutoProfile)
			r.Get("/api/databases/{id}/integrity-check", s.handleIntegrityCheck)
			r.Get("/api/databases/{id}/coverage-check", s.handleCoverageCheck)
			r.Post("/api/databases/{id}/quality-rules", s.handleCreateQualityRule)

			r.Post("/api/databases/{id}/statistics/check", s.handleCheckStatistics)
			r.Put("/api/databases/{id}/statistics/settings", s.handleSaveStatisticsSettings)
			r.Post("/api/databases/{id}/statistics/silences", s.handleSilenceStatistics)
			r.Delete("/api/statistics-silences/{id}", s.handleDeleteStatisticsSilence)

			// Share requests: editors ask, an administrator decides. Metadata only; no download rights.
			r.Get("/api/share-requests/shareable", s.handleListShareable)
			r.Get("/api/share-requests/mine", s.handleMyShareRequests)
			r.Post("/api/share-requests", s.handleCreateShareRequest)
			r.Post("/api/share-requests/{id}/cancel", s.handleCancelShareRequest)
			r.Post("/api/share-requests/{id}/link", s.handleRevealShareLink)
			r.Post("/api/databases/{id}/quality-rules/run", s.handleRunQualityRules)
			r.Put("/api/quality-rules/{id}/enabled", s.handleSetQualityRuleEnabled)
			r.Delete("/api/quality-rules/{id}", s.handleDeleteQualityRule)
			r.Get("/api/databases/{id}/invalid-objects", s.handleInvalidObjects)
		})

		// --- admin only: users, monitored databases, instance settings ---
		r.Group(func(r chi.Router) {
			r.Use(s.requireRole(auth.RoleAdmin))

			r.Get("/api/audit-log", s.handleListAuditLog)
			r.Post("/api/version/check", s.handleCheckVersion)
			r.Get("/api/settings/sso", s.handleGetSSOSettings)
			r.Put("/api/settings/sso", s.handlePutSSOSettings)
			r.Post("/api/settings/sso/test", s.handleTestSSOSettings)

			r.Get("/api/report-schedules", s.handleListReportSchedules)
			r.Post("/api/report-schedules", s.handleCreateReportSchedule)
			r.Put("/api/report-schedules/{id}", s.handleUpdateReportSchedule)
			r.Delete("/api/report-schedules/{id}", s.handleDeleteReportSchedule)
			r.Post("/api/report-schedules/{id}/run", s.handleRunReportScheduleNow)

			// Dumps contain raw customer data and imports write to databases: admin only.
			r.Get("/api/share-requests", s.handleListShareRequests)
			r.Post("/api/share-requests/{id}/approve", s.handleApproveShareRequest)
			r.Post("/api/share-requests/{id}/reject", s.handleRejectShareRequest)
			r.Get("/api/dump-jobs", s.handleListDumpJobs)
			r.Get("/api/dump-jobs/{id}", s.handleGetDumpJob)
			r.Get("/api/dump-jobs/{id}/logs", s.handleDumpJobLogs)
			r.Get("/api/dump-jobs/{id}/events", s.handleDumpJobEvents)
			r.Post("/api/dump-jobs/{id}/cancel", s.handleCancelDumpJob)
			r.Delete("/api/dump-jobs/{id}", s.handleDeleteDumpJob)
			r.Get("/api/dump-jobs/{id}/download", s.handleDownloadDump)
			r.Post("/api/dump-jobs/{id}/shares", s.handleCreateShare)
			r.Get("/api/dump-jobs/{id}/shares", s.handleListShares)
			r.Delete("/api/dump-shares/{id}", s.handleRevokeShare)
			r.Post("/api/dumps/upload", s.handleUploadDump)
			r.Post("/api/databases/{id}/exports", s.handleStartExport)
			r.Post("/api/databases/{id}/anonymize/plan", s.handleAnonymizePlan)
			r.Post("/api/databases/{id}/anonymize/preview", s.handleAnonymizePreview)
			r.Get("/api/dump-destinations", s.handleListDestinations)
			r.Post("/api/dump-destinations", s.handleCreateDestination)
			r.Post("/api/dump-destinations/test", s.handleTestDestination)
			r.Put("/api/dump-destinations/{id}", s.handleUpdateDestination)
			r.Delete("/api/dump-destinations/{id}", s.handleDeleteDestination)
			r.Post("/api/dump-jobs/{id}/send", s.handleSendDump)
			r.Get("/api/anonymization-templates", s.handleListAnonTemplates)
			r.Post("/api/anonymization-templates", s.handleCreateAnonTemplate)
			r.Put("/api/anonymization-templates/{id}", s.handleUpdateAnonTemplate)
			r.Delete("/api/anonymization-templates/{id}", s.handleDeleteAnonTemplate)
			r.Post("/api/databases/{id}/imports", s.handleStartImport)
			r.Get("/api/databases/{id}/import-connection", s.handleGetImportConnection)
			r.Put("/api/databases/{id}/import-connection", s.handleSetImportConnection)
			r.Get("/api/dump-schedules", s.handleListDumpSchedules)
			r.Post("/api/dump-schedules", s.handleCreateDumpSchedule)
			r.Put("/api/dump-schedules/{id}", s.handleUpdateDumpSchedule)
			r.Delete("/api/dump-schedules/{id}", s.handleDeleteDumpSchedule)
			r.Post("/api/dump-schedules/{id}/run", s.handleRunDumpScheduleNow)
			r.Get("/api/admin/backup", s.handleDownloadBackup)
			r.Get("/api/users", s.handleListUsers)
			r.Post("/api/users", s.handleCreateUser)
			r.Put("/api/users/{id}/role", s.handleUpdateUserRole)
			r.Delete("/api/users/{id}/2fa", s.handleAdminReset2FA)
			r.Delete("/api/users/{id}", s.handleDeleteUser)

			r.Post("/api/drift-watches", s.handleCreateDriftWatch)
			r.Put("/api/drift-watches/{id}", s.handleUpdateDriftWatch)
			r.Delete("/api/drift-watches/{id}", s.handleDeleteDriftWatch)
			r.Post("/api/databases", s.handleCreateDatabase)
			r.Put("/api/databases/{id}", s.handleUpdateDatabase)
			r.Delete("/api/databases/{id}", s.handleDeleteDatabase)

			r.Get("/api/settings/webhooks", s.handleListWebhookChannels)
			r.Put("/api/settings/webhooks", s.handleSaveWebhookChannels)
			r.Post("/api/settings/webhooks/test", s.handleTestWebhookChannel)
			r.Get("/api/settings/alert-rules", s.handleListAlertRules)
			r.Put("/api/settings/alert-rules", s.handleSaveAlertRules)
			r.Post("/api/settings/alerts/flush-digests", s.handleFlushDigests)
			r.Get("/api/settings/retention", s.handleGetRetentionSettings)
			r.Put("/api/settings/retention", s.handleSaveRetentionSettings)
			r.Post("/api/settings/retention/prune", s.handleTriggerRetentionNow)
			r.Get("/api/settings/retention/archives", s.handleListRetentionArchives)
			r.Get("/api/settings/retention/archives/{name}", s.handleDownloadRetentionArchive)
			r.Get("/api/settings/ai-summary", s.handleGetSummaryConfig)
			r.Put("/api/settings/ai-summary", s.handleSaveSummaryConfig)
			r.Post("/api/settings/ai-summary/preview", s.handleSummaryPreview)
			r.Get("/api/settings/ai", s.handleGetAISettings)
			r.Put("/api/settings/ai", s.handleSaveAISettings)
		})
	})

	spa := webui.Handler()
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		spa.ServeHTTP(w, r)
	})

	return r
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
