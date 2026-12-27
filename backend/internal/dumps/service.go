// SPDX-License-Identifier: AGPL-3.0-only

// Package dumps runs export and import jobs for monitored databases.
//
// Export only reads, through the same read-only adapters the diff engine uses.
// Import writes, so it is gated three ways: the database must have a separate
// write connection configured (the monitoring one is never used to write), the
// engine must have a verified writer, and the API restricts it to admins.
//
// Every job persists its progress and log lines to the store, so a closed
// browser tab or a restart loses nothing, and fans out live events through a
// Broker for the SSE endpoint.
package dumps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

// maxConcurrent bounds simultaneous jobs; each can stream a large table.
const maxConcurrent = 2

type Service struct {
	store *store.Store
	box   *crypto.Box
	dir   string

	Broker *Broker
	mailer Mailer

	sem chan struct{}

	mu        sync.Mutex
	cancels   map[string]context.CancelFunc
	importing map[string]bool // target database ids with an import in flight
	tickets   map[string]ticket
	wg        sync.WaitGroup
}

// New creates the service; dir is where encrypted dump files live (created if absent).
func New(s *store.Store, box *crypto.Box, dir string) (*Service, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating dumps directory: %w", err)
	}
	// Anything left running by a crash can never finish.
	if _, err := s.FailInterruptedDumpJobs(context.Background()); err != nil {
		return nil, err
	}
	// Half-written files from a crash are useless and may hold customer data.
	if parts, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(parts) > 0 {
		for _, p := range parts {
			_ = os.Remove(p)
		}
	}
	return &Service{
		store:     s,
		box:       box,
		dir:       dir,
		Broker:    NewBroker(),
		sem:       make(chan struct{}, maxConcurrent),
		cancels:   map[string]context.CancelFunc{},
		importing: map[string]bool{},
	}, nil
}

// Wait blocks until running jobs finish (used by tests and graceful shutdown).
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) filePath(name string) string { return filepath.Join(s.dir, filepath.Base(name)) }

// run executes fn as a tracked, cancellable job.
func (s *Service) run(jobID string, fn func(ctx context.Context, j *jobCtx) error) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancels[jobID] = cancel
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.cancels, jobID)
			s.mu.Unlock()
		}()

		// Wait for a slot, but give up if cancelled while queued.
		select {
		case s.sem <- struct{}{}:
			defer func() { <-s.sem }()
		case <-ctx.Done():
			s.finish(jobID, store.DumpCancelled, "cancelled before it started", "", 0)
			return
		}

		_ = s.store.MarkDumpRunning(context.Background(), jobID)
		j := &jobCtx{svc: s, id: jobID}
		s.Broker.Publish(jobID, Event{Type: "status", Status: store.DumpRunning})

		var fileName string
		var fileBytes int64
		j.onFile = func(name string, n int64) { fileName, fileBytes = name, n }

		err := func() (err error) {
			// A panic in an engine driver must fail the job, not the server.
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("internal error: %v", r)
				}
			}()
			return fn(ctx, j)
		}()

		switch {
		case err == nil:
			j.flushProgress(true)
			s.finish(jobID, store.DumpSucceeded, "", fileName, fileBytes)
		case errors.Is(err, context.Canceled) || ctx.Err() != nil:
			j.log("warn", "cancelled")
			s.finish(jobID, store.DumpCancelled, "cancelled", "", 0)
		default:
			j.log("error", err.Error())
			s.finish(jobID, store.DumpFailed, err.Error(), "", 0)
		}
	}()
}

func (s *Service) finish(jobID, status, errMsg, fileName string, fileBytes int64) {
	_ = s.store.FinishDumpJob(context.Background(), jobID, status, errMsg, fileName, fileBytes)
	job, _ := s.store.GetDumpJob(context.Background(), jobID)
	s.Broker.Publish(jobID, Event{Type: "done", Status: status, Error: errMsg, Job: job})
}

// Cancel stops a queued or running job. It reports whether the job was active.
func (s *Service) Cancel(jobID string) bool {
	s.mu.Lock()
	cancel, ok := s.cancels[jobID]
	s.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

// DeleteJob removes a finished job, its logs, shares and file.
func (s *Service) DeleteJob(ctx context.Context, jobID string) error {
	job, err := s.store.GetDumpJob(ctx, jobID)
	if err != nil || job == nil {
		return err
	}
	if job.Status == store.DumpQueued || job.Status == store.DumpRunning {
		return errors.New("job is still running; cancel it first")
	}
	if job.FileName != "" {
		if err := os.Remove(s.filePath(job.FileName)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("removing dump file: %w", err)
		}
	}
	return s.store.DeleteDumpJob(ctx, jobID)
}

// openSource opens a read-only adapter for a monitored database.
func (s *Service) openSource(ctx context.Context, databaseID string) (adapters.DBAdapter, *store.MonitoredDatabase, error) {
	db, err := s.store.GetMonitoredDatabase(ctx, databaseID)
	if err != nil {
		return nil, nil, err
	}
	if db == nil {
		return nil, nil, fmt.Errorf("monitored database %s not found", databaseID)
	}
	connStr, err := s.box.DecryptConnection(db.ConnectionStringEncrypted)
	if err != nil {
		return nil, nil, fmt.Errorf("reading connection string: %w", err)
	}
	a, err := registry.New(db.EngineType, connStr)
	return a, db, err
}

// ---- per-job helpers --------------------------------------------------------

type jobCtx struct {
	svc    *Service
	id     string
	onFile func(name string, bytes int64)

	tablesTotal int
	tablesDone  int
	rowsDone    int64
	current     string
	lastFlush   time.Time
}

func (j *jobCtx) log(level, msg string) {
	l, err := j.svc.store.AppendDumpLog(context.Background(), j.id, level, msg)
	if err != nil {
		return
	}
	j.svc.Broker.Publish(j.id, Event{Type: "log", Log: &l})
}

func (j *jobCtx) logf(level, format string, a ...any) { j.log(level, fmt.Sprintf(format, a...)) }

// progress records counters; the store write and the live event are throttled
// so a million-row table does not turn into a million UPDATEs.
func (j *jobCtx) progress(tablesTotal, tablesDone int, rowsDone int64, current string) {
	j.tablesTotal, j.tablesDone, j.rowsDone, j.current = tablesTotal, tablesDone, rowsDone, current
	j.flushProgress(false)
}

func (j *jobCtx) flushProgress(force bool) {
	if !force && time.Since(j.lastFlush) < 400*time.Millisecond {
		return
	}
	j.lastFlush = time.Now()
	_ = j.svc.store.UpdateDumpProgress(context.Background(), j.id, j.tablesTotal, j.tablesDone, j.rowsDone, j.current)
	j.svc.Broker.Publish(j.id, Event{Type: "progress", Progress: &Progress{
		TablesTotal: j.tablesTotal, TablesDone: j.tablesDone, RowsDone: j.rowsDone, CurrentTable: j.current,
	}})
}
