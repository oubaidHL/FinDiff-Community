// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/api"
	"github.com/networkini/findiff/backend/internal/api/ws"
	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/config"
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
	"github.com/networkini/findiff/backend/internal/version"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	box, err := crypto.New(cfg.MasterKeyB64)
	if err != nil {
		log.Fatalf("crypto: %v", err)
	}

	s, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer s.Close()

	authSvc := auth.New(s)
	rec := telemetry.New(s)

	if err := bootstrapAdminUser(s); err != nil {
		log.Fatalf("bootstrap admin user: %v", err)
	}

	dispatcher := notify.NewDispatcher(s, box, rec)
	hub := ws.NewHub()
	snapshotSvc := diffengine.NewService(s, box, rec, dispatcher, hub)

	aiUploadsDir := filepath.Join(cfg.DataDir, "ai_uploads")
	if err := os.MkdirAll(aiUploadsDir, 0o700); err != nil {
		log.Fatalf("creating AI uploads directory: %v", err)
	}
	_ = os.Chmod(aiUploadsDir, 0o700) // made readable for everyone by older versions
	aiSvc := ai.NewService(s, box, aiUploadsDir)

	dumpSvc, err := dumps.New(s, box, filepath.Join(cfg.DataDir, "dumps"))
	if err != nil {
		log.Fatalf("dumps: %v", err)
	}
	dumpSvc.SetMailer(dispatcher)

	if err := s.NoteUntickedColumns(context.Background()); err != nil {
		log.Printf("looking for columns that are switched off: %v", err)
	}

	if err := telemetry.CleanOldMessages(context.Background(), s, box); err != nil {
		log.Printf("cleaning the messages of an older version: %v", err)
	}

	sched := scheduler.New(s, snapshotSvc, rec, aiSvc)
	reportSvc := reportsched.New(s, dispatcher)
	sched.SetReportRunner(func(ctx context.Context) { reportSvc.RunDue(ctx, time.Now()) })
	sched.SetDumpRunner(func(ctx context.Context) { dumpSvc.RunDueSchedules(ctx, time.Now()) })
	sched.SetDigestFlusher(dispatcher.FlushDigests)
	sched.SetNoticeSender(dispatcher.SendNotice)
	qualitySvc := quality.New(s, box)
	sched.SetQualityRunner(func(ctx context.Context) { qualitySvc.RunDue(ctx, time.Now(), rec, dispatcher.SendNotice) })
	statsSvc := statswatch.New(s, box, rec, dispatcher)
	sched.SetStatisticsRunner(statsSvc.RunDue)
	summarySvc := dailysummary.New(s, aiSvc, dispatcher, rec)
	sched.SetSummaryRunner(summarySvc.RunDue)
	if err := sched.Reload(context.Background()); err != nil {
		log.Printf("scheduler: initial load failed: %v", err)
	}

	server := api.NewServer(s, box, authSvc, rec, snapshotSvc, sched, dispatcher, aiSvc, hub)
	server.SetSummaryService(summarySvc)
	server.SetDumpService(dumpSvc)
	ssoStore := sso.NewStore(s, box)
	server.SetSSO(ssoStore, sso.NewFlow(ssoStore, box))
	server.SetQualityService(qualitySvc)
	server.SetStatisticsService(statsSvc)
	server.SetReportScheduler(reportSvc)

	if tok := os.Getenv("FINDIFF_METRICS_TOKEN"); tok != "" {
		server.SetMetricsToken(tok)
		log.Printf("metrics endpoint enabled at /api/metrics")
	}

	// Telling people a newer release exists. One public JSON file, no identifiers sent;
	// FINDIFF_UPDATE_CHECK=false turns it off for networks that must not call out.
	updates := updatecheck.New(version.Version, os.Getenv("FINDIFF_UPDATE_URL"), os.Getenv("FINDIFF_UPDATE_CHECK") != "false")
	go updates.Run(context.Background())
	server.SetUpdateChecker(updates)

	log.Printf("FinDiff %s listening on :%s", version.Version, cfg.Port)
	// No overall read or write limit: dump uploads, downloads and live streams may take long.
	srv := &http.Server{Addr: ":" + cfg.Port, Handler: server.Router(), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("server: %v", err)
	}
}

// bootstrapAdminUser creates the single admin account from
// FINDIFF_ADMIN_USERNAME/FINDIFF_ADMIN_PASSWORD on first run, if no user
// exists yet;
// this makes local development and Docker deployment work without a manual
// SQL insert.
func bootstrapAdminUser(s *store.Store) error {
	ctx := context.Background()
	count, err := s.CountUsers(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	username := os.Getenv("FINDIFF_ADMIN_USERNAME")
	password := os.Getenv("FINDIFF_ADMIN_PASSWORD")
	if username == "" || password == "" {
		log.Println("no admin user exists and FINDIFF_ADMIN_USERNAME/FINDIFF_ADMIN_PASSWORD are not set; login will fail until one is created")
		return nil
	}

	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if _, err := s.CreateUser(ctx, username, hash); err != nil {
		return err
	}
	log.Printf("created admin user %q", username)
	return nil
}
