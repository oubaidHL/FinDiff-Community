// SPDX-License-Identifier: AGPL-3.0-only

// Package scheduler runs one recurring snapshot job per active monitored
// database, on that database's own snapshot_interval_seconds. Because
// databases are added/edited at runtime through the API (not known at
// startup), the whole cron schedule is rebuilt on demand via Reload rather
// than trying to diff and patch individual cron entries.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/diffengine"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/retention"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

type Scheduler struct {
	store     *store.Store
	snapshots *diffengine.Service
	telemetry *telemetry.Recorder
	ai        *ai.Service

	// flushDigests sends queued digest alerts; set via SetDigestFlusher.
	flushDigests func(context.Context) (int, error)
	// runSummaries produces the AI daily summaries that are due; set via SetSummaryRunner.
	runSummaries func(context.Context)
	// runDumps starts the dump schedules that are due; set via SetDumpRunner.
	runDumps func(context.Context)
	// runReports sends the scheduled compliance reports that are due; set via SetReportRunner.
	runReports func(context.Context)
	// runQuality checks the data-quality rules that are due; set via SetQualityRunner.
	runQuality func(context.Context)
	// runStatistics checks the optimizer statistics that are due; set via SetStatisticsRunner.
	runStatistics func(context.Context)
	// sendNotice delivers a plain message through the alert channels; set via SetNoticeSender.
	sendNotice func(context.Context, notify.Notice)

	mu   sync.Mutex
	cron *cron.Cron
}

func New(s *store.Store, snapshots *diffengine.Service, rec *telemetry.Recorder, aiSvc *ai.Service) *Scheduler {
	return &Scheduler{store: s, snapshots: snapshots, telemetry: rec, ai: aiSvc}
}

// SetDigestFlusher registers the function the daily digest job calls. It is a
// setter rather than a constructor argument so existing callers are unchanged.
func (sch *Scheduler) SetDigestFlusher(f func(context.Context) (int, error)) {
	sch.mu.Lock()
	defer sch.mu.Unlock()
	sch.flushDigests = f
}

// SetSummaryRunner registers the daily-summary job (checked every 10 minutes;
// the runner itself decides whether anything is due).
func (sch *Scheduler) SetSummaryRunner(f func(context.Context)) {
	sch.mu.Lock()
	defer sch.mu.Unlock()
	sch.runSummaries = f
}

// SetDumpRunner registers the job that starts due scheduled exports/imports (checked every minute).
func (sch *Scheduler) SetDumpRunner(f func(context.Context)) {
	sch.mu.Lock()
	defer sch.mu.Unlock()
	sch.runDumps = f
}

// SetReportRunner registers the job that sends due scheduled compliance reports (checked every minute).
func (sch *Scheduler) SetReportRunner(f func(context.Context)) {
	sch.mu.Lock()
	defer sch.mu.Unlock()
	sch.runReports = f
}

// SetQualityRunner registers the daily data-quality job (looked at every hour).
func (sch *Scheduler) SetQualityRunner(f func(context.Context)) {
	sch.mu.Lock()
	defer sch.mu.Unlock()
	sch.runQuality = f
}

// SetStatisticsRunner registers the job that watches the optimizer statistics (looked at every 5 minutes).
func (sch *Scheduler) SetStatisticsRunner(f func(context.Context)) {
	sch.mu.Lock()
	defer sch.mu.Unlock()
	sch.runStatistics = f
}

// SetNoticeSender registers how the scheduler alerts people.
func (sch *Scheduler) SetNoticeSender(f func(context.Context, notify.Notice)) {
	sch.mu.Lock()
	defer sch.mu.Unlock()
	sch.sendNotice = f
}

// Reload stops any existing schedule and rebuilds it from the current set of
// active monitored databases. Call it at startup and whenever a monitored
// database is added, removed, or has its interval changed.
func (sch *Scheduler) Reload(ctx context.Context) error {
	sch.mu.Lock()
	defer sch.mu.Unlock()

	if sch.cron != nil {
		sch.cron.Stop()
	}

	c := cron.New()
	databases, err := sch.store.ListMonitoredDatabases(ctx)
	if err != nil {
		return fmt.Errorf("loading monitored databases for scheduler: %w", err)
	}

	for _, db := range databases {
		if !db.IsActive {
			continue
		}
		databaseID := db.ID
		mappings, err := sch.store.ListMonitoredTableMappings(ctx, databaseID)
		if err != nil {
			return fmt.Errorf("loading tables for scheduler: %w", err)
		}
		last, err := sch.store.LastScanStartedAt(ctx, databaseID)
		if err != nil {
			return fmt.Errorf("loading the last scan of %s: %w", databaseID, err)
		}
		if last.IsZero() {
			last = db.CreatedAt
		}
		c.Schedule(newInterval(last, tickSeconds(db.SnapshotIntervalSeconds, mappings), time.Now()), cron.FuncJob(func() { sch.runSnapshot(databaseID) }))
	}

	if _, err := c.AddFunc("0 2 * * *", sch.runRetention); err != nil {
		log.Printf("scheduler: failed to schedule nightly retention: %v", err)
	}

	if _, err := c.AddFunc("*/10 * * * *", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := sch.expireExpectedChanges(ctx); err != nil {
			sch.telemetry.Emit(ctx, "EXPECTED_CHANGE_FAILED", "scheduler", telemetry.Error, nil, err.Error(), nil)
		}
	}); err != nil {
		log.Printf("scheduler: failed to schedule expected-change expiry: %v", err)
	}

	if sch.runQuality != nil {
		run := sch.runQuality
		if _, err := c.AddJob("15 * * * *", cron.NewChain(cron.SkipIfStillRunning(cron.DiscardLogger)).Then(cron.FuncJob(func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
			defer cancel()
			run(ctx)
		}))); err != nil {
			log.Printf("scheduler: failed to schedule data-quality checks: %v", err)
		}
	}

	if sch.runStatistics != nil {
		run := sch.runStatistics
		if _, err := c.AddJob("*/5 * * * *", cron.NewChain(cron.SkipIfStillRunning(cron.DiscardLogger)).Then(cron.FuncJob(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
			defer cancel()
			run(ctx)
		}))); err != nil {
			log.Printf("scheduler: failed to schedule the statistics checks: %v", err)
		}
	}

	if _, err := c.AddFunc("@every 1m", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		sch.snapshots.RunDueDriftWatches(ctx)
	}); err != nil {
		log.Printf("scheduler: failed to schedule drift watches: %v", err)
	}

	if sch.runReports != nil {
		run := sch.runReports
		if _, err := c.AddFunc("* * * * *", func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			run(ctx)
		}); err != nil {
			log.Printf("scheduler: failed to schedule report runner: %v", err)
		}
	}

	if sch.runDumps != nil {
		run := sch.runDumps
		if _, err := c.AddFunc("* * * * *", func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			run(ctx)
		}); err != nil {
			log.Printf("scheduler: failed to schedule dump runner: %v", err)
		}
	}

	if sch.runSummaries != nil {
		run := sch.runSummaries
		if _, err := c.AddFunc("*/10 * * * *", func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			run(ctx)
		}); err != nil {
			log.Printf("scheduler: failed to schedule daily summaries: %v", err)
		}
	}

	if sch.flushDigests != nil {
		flush := sch.flushDigests
		if _, err := c.AddFunc("0 8 * * *", func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if _, err := flush(ctx); err != nil {
				sch.telemetry.Emit(ctx, "DIGEST_FAILED", "scheduler", telemetry.Error, nil, "daily digest run failed: "+err.Error(), nil)
			}
		}); err != nil {
			log.Printf("scheduler: failed to schedule daily digest: %v", err)
		}
	}

	c.Start()
	sch.cron = c
	return nil
}

// tickSeconds is how often a database's job runs: its own interval, or sooner when one of its
// tables asks for more. The scan then skips the tables whose time has not come.
func tickSeconds(databaseInterval int, mappings []store.TableMapping) int {
	tick := max(databaseInterval, 60)
	for _, m := range mappings {
		if m.SnapshotIntervalSeconds != nil {
			tick = min(tick, max(*m.SnapshotIntervalSeconds, 60))
		}
	}
	return tick
}

// startDelay is how soon after a (re)start an overdue scan runs.
const startDelay = 5 * time.Second

// interval repeats every so often, counted from the last scan rather than from now. Counting from
// now would push the next scan back at every restart and at every edit of any database, so with a
// long interval it might never run.
type interval struct {
	first time.Time
	every cron.ConstantDelaySchedule
}

func newInterval(last time.Time, seconds int, now time.Time) interval {
	every := cron.Every(time.Duration(seconds) * time.Second)
	first := last.Add(every.Delay)
	if soonest := now.Add(startDelay); first.Before(soonest) {
		first = soonest
	}
	if latest := now.Add(every.Delay); first.After(latest) { // the clock was set back
		first = latest
	}
	return interval{first: first, every: every}
}

func (i interval) Next(t time.Time) time.Time {
	if t.Before(i.first) {
		return i.first
	}
	return i.every.Next(t)
}

func (sch *Scheduler) runRetention() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	result, err := retention.Prune(ctx, sch.store)
	if err != nil {
		log.Printf("scheduler: retention prune failed: %v", err)
		sch.telemetry.Emit(ctx, "RETENTION_FAILED", "retention", telemetry.Error, nil, err.Error(), nil)
		return
	}

	log.Printf("scheduler: retention prune removed %d diff_events, %d snapshots (retention: %d days)",
		result.DiffEventsDeleted, result.SnapshotsDeleted, result.RetentionDays)
	sch.telemetry.Emit(ctx, "RETENTION_PRUNED", "retention", telemetry.Info,
		nil, fmt.Sprintf("pruned %d diff_events and %d snapshots older than %d days", result.DiffEventsDeleted, result.SnapshotsDeleted, result.RetentionDays), nil)

	aiResult, err := retention.PruneAIChat(ctx, sch.store, sch.ai)
	if err != nil {
		log.Printf("scheduler: AI chat retention prune failed: %v", err)
		sch.telemetry.Emit(ctx, "RETENTION_FAILED", "retention", telemetry.Error, nil, err.Error(), nil)
		return
	}
	log.Printf("scheduler: AI chat retention prune removed %d conversation(s), %d attachment(s) (retention: %d days)",
		aiResult.ConversationsDeleted, aiResult.AttachmentsDeleted, aiResult.RetentionDays)
	sch.telemetry.Emit(ctx, "RETENTION_PRUNED", "retention", telemetry.Info,
		nil, fmt.Sprintf("pruned %d AI conversation(s) and %d attachment(s) older than %d days", aiResult.ConversationsDeleted, aiResult.AttachmentsDeleted, aiResult.RetentionDays), nil)
}

// expireExpectedChanges closes the announced windows that ended without the change and says so:
// "we planned this and it did not happen" is worth an alert.
func (sch *Scheduler) expireExpectedChanges(ctx context.Context) error {
	expired, err := sch.store.ExpireStaleExpectedChanges(ctx, time.Now().UTC())
	if err != nil {
		return err
	}
	for _, e := range expired {
		where := "any table"
		if e.TableName != "" {
			where = e.TableName
		}
		msg := fmt.Sprintf("Expected change \"%s\" (%s) was not seen before %s.", e.Description, where, e.ExpectedTo.UTC().Format("2006-01-02 15:04 UTC"))
		id := e.DatabaseID
		sch.telemetry.Emit(ctx, "EXPECTED_CHANGE_MISSED", "scheduler", telemetry.Warn, &id, msg, nil)
		if sch.sendNotice != nil {
			sch.sendNotice(ctx, notify.Notice{DatabaseID: e.DatabaseID, Kind: "EXPECTED_CHANGE_MISSED", Table: e.TableName, Title: "Expected change did not happen", Text: msg})
		}
	}
	return nil
}

// TriggerRetentionNow runs the prune immediately — used by the manual
// "Prune now" action in Settings rather than waiting for the nightly job.
func (sch *Scheduler) TriggerRetentionNow(ctx context.Context) (retention.PruneResult, error) {
	result, err := retention.Prune(ctx, sch.store)
	if err != nil {
		return result, err
	}
	if _, err := retention.PruneAIChat(ctx, sch.store, sch.ai); err != nil {
		return result, fmt.Errorf("pruning AI chat history: %w", err)
	}
	if err := sch.expireExpectedChanges(ctx); err != nil {
		return result, fmt.Errorf("expiring stale expected changes: %w", err)
	}
	return result, nil
}

func (sch *Scheduler) runSnapshot(databaseID string) {
	ctx, cancel := context.WithTimeout(context.Background(), diffengine.ScanTimeout)
	defer cancel()

	results, err := sch.snapshots.SnapshotDatabaseIfIdle(ctx, databaseID)
	if errors.Is(err, diffengine.ErrScanRunning) {
		return // reported by the scan service; the next tick will find what this one would have
	}
	if err != nil {
		log.Printf("scheduler: snapshot failed for database %s: %v", databaseID, err)
		return
	}
	for _, r := range results {
		if r.Error != nil {
			log.Printf("scheduler: table %s in database %s failed: %v", r.TableName, databaseID, r.Error)
		} else if r.DiffCount > 0 {
			log.Printf("scheduler: table %s in database %s: %d diff event(s)", r.TableName, databaseID, r.DiffCount)
		}
	}
}
