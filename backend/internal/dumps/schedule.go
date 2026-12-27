// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

const (
	MinScheduleMinutes = 5
	MaxScheduleMinutes = 30 * 24 * 60
)

// ValidateSchedule checks a schedule before it is stored.
func (s *Service) ValidateSchedule(ctx context.Context, d store.DumpSchedule) error {
	if d.Name == "" {
		return errors.New("name is required")
	}
	if d.IntervalMinutes < MinScheduleMinutes || d.IntervalMinutes > MaxScheduleMinutes {
		return fmt.Errorf("interval must be between %d minutes and %d days", MinScheduleMinutes, MaxScheduleMinutes/(24*60))
	}
	if d.KeepLast < 0 || d.KeepLast > 365 {
		return errors.New("keep_last must be between 0 and 365")
	}
	db, err := s.store.GetMonitoredDatabase(ctx, d.DatabaseID)
	if err != nil {
		return err
	}
	if db == nil {
		return errors.New("database not found")
	}
	switch d.Kind {
	case store.DumpKindExport:
		var opts ExportOptions
		_ = json.Unmarshal([]byte(d.OptionsJSON), &opts)
		if opts.Anonymize != nil {
			if _, _, err := s.resolveAnonymize(ctx, opts.Anonymize); err != nil {
				return err
			}
		}
		if err := s.checkDestinations(ctx, opts.Destinations); err != nil {
			return err
		}
	case store.DumpKindImport:
		var opts ImportOptions
		_ = json.Unmarshal([]byte(d.OptionsJSON), &opts)
		if opts.Mode != ModeAppend && opts.Mode != ModeReplace {
			return errors.New("options.mode must be append or replace")
		}
		if opts.DryRun {
			return errors.New("a schedule cannot be a dry run")
		}
		src, err := s.store.GetMonitoredDatabase(ctx, d.SourceDatabaseID)
		if err != nil {
			return err
		}
		if src == nil {
			return errors.New("source database not found")
		}
		if d.SourceDatabaseID == d.DatabaseID {
			return errors.New("a scheduled import must load a different database than its target")
		}
		enc, err := s.store.GetImportConnection(ctx, db.ID)
		if err != nil {
			return err
		}
		if enc == "" {
			return ErrImportDisabled
		}
	default:
		return errors.New("kind must be export or import")
	}
	return nil
}

// RunDueSchedules starts every schedule whose time has come. It is called by
// the scheduler once a minute and is safe to call more often.
func (s *Service) RunDueSchedules(ctx context.Context, now time.Time) {
	s.refreshScheduleStatuses(ctx)

	due, err := s.store.ListDueDumpSchedules(ctx, now)
	if err != nil {
		return
	}
	for _, sch := range due {
		// a run that takes longer than the interval is left to finish: the next one starts after it
		if job, err := s.store.GetDumpJob(ctx, sch.LastJobID); err == nil && job != nil && (job.Status == store.DumpQueued || job.Status == store.DumpRunning) {
			continue
		}
		next := nextRun(sch.NextRunAt, sch.IntervalMinutes, now)
		jobID, runErr := s.runSchedule(ctx, sch)
		status := "RUNNING"
		if runErr != nil {
			status = "ERROR: " + runErr.Error()
			if len(status) > 300 {
				status = status[:300]
			}
		}
		_ = s.store.RecordDumpScheduleRun(ctx, sch.ID, jobID, status, next)
		if sch.Kind == store.DumpKindExport {
			s.applyRetention(ctx, sch)
		}
	}
}

// nextRun counts from the planned time, not from now, so a nightly export stays at its hour.
// Runs missed while FinDiff was off are skipped, not caught up.
func nextRun(planned time.Time, intervalMinutes int, now time.Time) time.Time {
	interval := time.Duration(intervalMinutes) * time.Minute
	if planned.After(now) {
		return planned
	}
	return planned.Add((now.Sub(planned)/interval + 1) * interval)
}

func (s *Service) runSchedule(ctx context.Context, sch store.DumpSchedule) (string, error) {
	switch sch.Kind {
	case store.DumpKindExport:
		var opts ExportOptions
		_ = json.Unmarshal([]byte(sch.OptionsJSON), &opts)
		return s.StartExport(ctx, ExportRequest{DatabaseID: sch.DatabaseID, Options: opts, CreatedBy: "schedule:" + sch.Name, ScheduleID: sch.ID})
	case store.DumpKindImport:
		src, err := s.store.LatestSucceededExport(ctx, sch.SourceDatabaseID)
		if err != nil {
			return "", err
		}
		if src == nil {
			return "", errors.New("the source database has no finished export yet")
		}
		var opts ImportOptions
		_ = json.Unmarshal([]byte(sch.OptionsJSON), &opts)
		return s.StartImport(ctx, ImportRequest{TargetDatabaseID: sch.DatabaseID, SourceJobID: src.ID, Options: opts, CreatedBy: "schedule:" + sch.Name, ScheduleID: sch.ID})
	}
	return "", errors.New("unknown schedule kind")
}

// refreshScheduleStatuses copies the final outcome of each schedule's last job onto the schedule.
func (s *Service) refreshScheduleStatuses(ctx context.Context) {
	all, err := s.store.ListDumpSchedules(ctx)
	if err != nil {
		return
	}
	for _, sch := range all {
		if sch.LastStatus != "RUNNING" || sch.LastJobID == "" {
			continue
		}
		job, err := s.store.GetDumpJob(ctx, sch.LastJobID)
		if err != nil || job == nil {
			continue
		}
		switch job.Status {
		case store.DumpSucceeded:
			_ = s.store.SetDumpScheduleStatus(ctx, sch.ID, "OK")
		case store.DumpFailed, store.DumpCancelled:
			msg := "ERROR: " + job.Error
			if len(msg) > 300 {
				msg = msg[:300]
			}
			_ = s.store.SetDumpScheduleStatus(ctx, sch.ID, msg)
		}
	}
}

// applyRetention deletes the oldest finished exports of a schedule beyond KeepLast.
func (s *Service) applyRetention(ctx context.Context, sch store.DumpSchedule) {
	if sch.KeepLast <= 0 {
		return
	}
	jobs, err := s.store.ListDumpJobs(ctx, "", store.DumpKindExport, sch.ID, 500)
	if err != nil {
		return
	}
	var finished []store.DumpJob
	for _, j := range jobs {
		if j.Status == store.DumpSucceeded {
			finished = append(finished, j)
		}
	}
	sort.SliceStable(finished, func(i, k int) bool { return finished[i].CreatedAt.After(finished[k].CreatedAt) })
	for i := sch.KeepLast; i < len(finished); i++ {
		if err := s.DeleteJob(ctx, finished[i].ID); err != nil && !os.IsNotExist(err) {
			continue
		}
	}
}

// RunScheduleNow starts one schedule immediately without disturbing its regular cadence.
func (s *Service) RunScheduleNow(ctx context.Context, id string) (string, error) {
	sch, err := s.store.GetDumpSchedule(ctx, id)
	if err != nil {
		return "", err
	}
	if sch == nil {
		return "", errors.New("schedule not found")
	}
	jobID, runErr := s.runSchedule(ctx, *sch)
	status := "RUNNING"
	if runErr != nil {
		status = "ERROR: " + runErr.Error()
	}
	_ = s.store.RecordDumpScheduleRun(ctx, sch.ID, jobID, status, sch.NextRunAt)
	return jobID, runErr
}
