// SPDX-License-Identifier: AGPL-3.0-only

package statswatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// checkTimeout bounds one reading. Oracle works out "stale" while it is asked, which takes a while in
// a database with many partitions.
const checkTimeout = 10 * time.Minute

var (
	ErrNotFound = errors.New("database not found")
	ErrRunning  = errors.New("the statistics of this database are being read at the moment")
)

type Service struct {
	store     *store.Store
	box       *crypto.Box
	telemetry *telemetry.Recorder
	send      func(context.Context, []notify.EventContext, *string)
	running   sync.Map // database id: being checked
	now       func() time.Time
	open      func(ctx context.Context, engine, connection string) (adapters.DBAdapter, error)
}

func New(s *store.Store, box *crypto.Box, rec *telemetry.Recorder, d *notify.Dispatcher) *Service {
	return &Service{store: s, box: box, telemetry: rec, send: d.DispatchBatch, now: time.Now, open: registry.Open}
}

// View is what the page shows.
type View struct {
	Engine    string               `json:"engine"`
	Settings  Settings             `json:"settings"`
	CheckedAt *time.Time           `json:"checked_at"`
	ReadAt    *time.Time           `json:"read_at"`
	LastError string               `json:"last_error"`
	Findings  []store.StatsFinding `json:"findings"`
	Silences  []store.StatsSilence `json:"silences"`
	Report    *ReportView          `json:"report"` // nil before the first reading
}

// ReportView is the newest reading, with one line for each table.
type ReportView struct {
	Tables    []TableView                  `json:"tables"`
	Runs      []adapters.StatisticsRun     `json:"runs"`
	Gaps      []adapters.StatisticsGap     `json:"gaps"`
	Settings  []adapters.StatisticsSetting `json:"settings"`
	RunsKnown bool                         `json:"runs_known"`
}

type PartCount struct {
	Total   int `json:"total"`
	Stale   int `json:"stale"`
	Missing int `json:"missing"`
	Locked  int `json:"locked"`
}

type TableView struct {
	adapters.StatisticsObject
	Watched bool      `json:"watched"`
	Parts   PartCount `json:"parts"`   // partitions and subpartitions
	Indexes PartCount `json:"indexes"` // and column statistics
}

func (svc *Service) database(ctx context.Context, id string) (*store.MonitoredDatabase, error) {
	db, err := svc.store.GetMonitoredDatabase(ctx, id)
	if err == nil && db == nil {
		err = ErrNotFound
	}
	return db, err
}

func (svc *Service) load(ctx context.Context, id string) (*store.MonitoredDatabase, store.StatsWatch, *adapters.StatisticsReport, error) {
	db, err := svc.database(ctx, id)
	if err != nil {
		return nil, store.StatsWatch{}, nil, err
	}
	w, err := svc.store.GetStatsWatch(ctx, id)
	if err != nil || w.ReportJSON == "" {
		return db, w, nil, err
	}
	var r adapters.StatisticsReport
	if err := json.Unmarshal([]byte(w.ReportJSON), &r); err != nil {
		return db, w, nil, fmt.Errorf("the saved statistics cannot be read: %w", err)
	}
	return db, w, &r, nil
}

func (svc *Service) watched(ctx context.Context, id string) (map[string]store.TableMapping, error) {
	mappings, err := svc.store.ListMonitoredTableMappings(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make(map[string]store.TableMapping, len(mappings))
	for _, m := range mappings {
		out[m.RawTableName] = m
	}
	return out, nil
}

// Get returns the newest reading. It does not connect to the monitored database.
func (svc *Service) Get(ctx context.Context, id string) (*View, error) {
	db, w, report, err := svc.load(ctx, id)
	if err != nil {
		return nil, err
	}
	v := &View{Engine: db.EngineType, Settings: parseSettings(db.EngineType, w.SettingsJSON), CheckedAt: w.CheckedAt, ReadAt: w.ReadAt, LastError: w.LastError}
	if v.Findings, err = svc.store.ListStatsFindings(ctx, id); err != nil {
		return nil, err
	}
	if v.Silences, err = svc.store.ListStatsSilences(ctx, id, svc.now()); err != nil {
		return nil, err
	}
	if report == nil {
		return v, nil
	}
	mappings, err := svc.watched(ctx, id)
	if err != nil {
		return nil, err
	}
	v.Report = summarize(report, mappings)
	return v, nil
}

func summarize(r *adapters.StatisticsReport, mappings map[string]store.TableMapping) *ReportView {
	out := &ReportView{Tables: []TableView{}, Runs: r.Runs, Gaps: r.Gaps, Settings: r.Settings, RunsKnown: r.RunsKnown}
	at := map[string]int{}
	for _, o := range r.Objects {
		i, ok := at[o.Table]
		if !ok {
			i = len(out.Tables)
			at[o.Table] = i
			_, watched := mappings[o.Table]
			out.Tables = append(out.Tables, TableView{StatisticsObject: adapters.StatisticsObject{Table: o.Table, Kind: adapters.StatsTable}, Watched: watched})
		}
		t := &out.Tables[i]
		var c *PartCount
		switch o.Kind {
		case adapters.StatsTable:
			t.StatisticsObject = o
			continue
		case adapters.StatsIndex, adapters.StatsColumns:
			c = &t.Indexes
		default:
			c = &t.Parts
			if _, watched := mappings[o.Name]; watched {
				t.Watched = true
			}
		}
		c.Total++
		if o.Stale {
			c.Stale++
		}
		if o.Missing {
			c.Missing++
		}
		if o.Locked != "" {
			c.Locked++
		}
	}
	if out.Runs == nil {
		out.Runs = []adapters.StatisticsRun{}
	}
	if out.Gaps == nil {
		out.Gaps = []adapters.StatisticsGap{}
	}
	if out.Settings == nil {
		out.Settings = []adapters.StatisticsSetting{}
	}
	slices.SortStableFunc(out.Runs, func(a, b adapters.StatisticsRun) int { return b.Start.Compare(a.Start) })
	return out
}

// Parts returns the partitions, indexes and column statistics of one table.
func (svc *Service) Parts(ctx context.Context, id, table string) ([]adapters.StatisticsObject, error) {
	_, _, report, err := svc.load(ctx, id)
	if err != nil {
		return nil, err
	}
	out := []adapters.StatisticsObject{}
	if report != nil {
		for _, o := range report.Objects {
			if o.Table == table && o.Kind != adapters.StatsTable {
				out = append(out, o)
			}
		}
	}
	return out, nil
}

func (svc *Service) SaveSettings(ctx context.Context, id string, set Settings) error {
	if _, err := svc.database(ctx, id); err != nil {
		return err
	}
	if err := set.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(set)
	if err != nil {
		return err
	}
	return svc.store.SaveStatsSettings(ctx, id, string(raw))
}

// Silence stops the alerts about a kind of problem of one subject for a while.
func (svc *Service) Silence(ctx context.Context, id, kind, subject string, hours int, by string) (string, error) {
	if _, err := svc.database(ctx, id); err != nil {
		return "", err
	}
	if kind != "" && !slices.Contains(Kinds, kind) {
		return "", fmt.Errorf("unknown kind of problem %q", kind)
	}
	if hours < 1 || hours > 24*365 {
		return "", errors.New("a snooze lasts between 1 hour and 365 days")
	}
	return svc.store.CreateStatsSilence(ctx, store.StatsSilence{DatabaseID: id, Kind: kind, Subject: subject, Until: svc.now().Add(time.Duration(hours) * time.Hour), CreatedBy: by})
}

func silenced(f store.StatsFinding, silences []store.StatsSilence) bool {
	return slices.ContainsFunc(silences, func(s store.StatsSilence) bool {
		return (s.Kind == "" || s.Kind == f.Kind) && (s.Subject == "" || s.Subject == f.Subject)
	})
}

// Check reads the statistics of one database, judges them and sends the alerts that are due.
func (svc *Service) Check(ctx context.Context, id string) error {
	if _, busy := svc.running.LoadOrStore(id, true); busy {
		return ErrRunning
	}
	defer svc.running.Delete(id)

	db, err := svc.database(ctx, id)
	if err != nil {
		return err
	}
	w, err := svc.store.GetStatsWatch(ctx, id)
	if err != nil {
		return err
	}
	set, now := parseSettings(db.EngineType, w.SettingsJSON), svc.now().UTC()
	report, err := svc.read(ctx, db, set, now)
	if err != nil {
		if w.LastError == "" { // said once, not at every check
			svc.telemetry.Emit(ctx, "STATS_CHECK_FAILED", "statswatch", telemetry.Warn, &id, "reading the optimizer statistics failed: "+err.Error(), nil)
		}
		// The time of the check may be what ran out.
		return errors.Join(err, svc.store.SaveStatsFailure(context.WithoutCancel(ctx), id, err.Error(), now))
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	if err := svc.store.SaveStatsReport(ctx, id, string(raw), now); err != nil {
		return err
	}
	mappings, err := svc.watched(ctx, id)
	if err != nil {
		return err
	}
	watched := make(map[string]bool, len(mappings))
	for name := range mappings {
		watched[name] = true
	}
	return svc.announce(ctx, db, mappings, evaluate(db.EngineType, report, set, watched, now), report, now)
}

func (svc *Service) read(ctx context.Context, db *store.MonitoredDatabase, set Settings, now time.Time) (*adapters.StatisticsReport, error) {
	conn, err := svc.box.DecryptConnection(db.ConnectionStringEncrypted)
	if err != nil {
		return nil, fmt.Errorf("reading connection string: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	a, err := svc.open(ctx, db.EngineType, conn)
	if err != nil {
		return nil, err
	}
	defer a.Close()
	reader, ok := a.(adapters.StatisticsReader)
	if !ok {
		return nil, errors.New("FinDiff cannot read the statistics of this engine")
	}
	return reader.ReadStatistics(ctx, now.Add(-runsWindow), set.Jobs)
}

// unread tells whether a kind of problem could not be judged this time because reading failed. What
// was found before is then kept: not seeing a problem does not mean that it is gone.
func unread(r *adapters.StatisticsReport, kind string) bool {
	aboutRuns := kind == KindFailed || kind == KindSlow || kind == KindNoRun
	return slices.ContainsFunc(r.Gaps, func(g adapters.StatisticsGap) bool {
		return g.Error != "" && aboutRuns == slices.Contains([]string{"runs", "tasks", "auto_job", "jobs"}, g.Part)
	})
}

func (svc *Service) announce(ctx context.Context, db *store.MonitoredDatabase, mappings map[string]store.TableMapping, found []finding, report *adapters.StatisticsReport, now time.Time) error {
	old, err := svc.store.ListStatsFindings(ctx, db.ID)
	if err != nil {
		return err
	}
	silences, err := svc.store.ListStatsSilences(ctx, db.ID, now)
	if err != nil {
		return err
	}
	before := make(map[string]store.StatsFinding, len(old))
	for _, f := range old {
		before[f.Key] = f
	}
	var open []store.StatsFinding
	var due []notify.EventContext
	var lines []string
	for _, f := range found {
		row := store.StatsFinding{DatabaseID: db.ID, Key: f.Key, Kind: f.Kind, Subject: f.Subject, Table: f.Table, Seen: f.Seen, Expected: f.Expected, FirstSeenAt: now}
		if b, ok := before[f.Key]; ok {
			row.FirstSeenAt, row.AlertedAt = b.FirstSeenAt, b.AlertedAt
			delete(before, f.Key)
		}
		row.AlertAfter = row.FirstSeenAt.Add(f.Wait)
		if row.AlertedAt == nil && !now.Before(row.AlertAfter) && !silenced(row, silences) {
			at := now
			row.AlertedAt = &at
			seen := row.Seen
			if f.Wait > 0 {
				seen += " It has been like this since " + row.FirstSeenAt.UTC().Format(dateFormat) + " at least."
			}
			due = append(due, event(db, mappings, row, seen, now))
			lines = append(lines, fmt.Sprintf("%s %s: %s", row.Kind, row.Subject, seen))
		}
		open = append(open, row)
	}
	for _, f := range before {
		if unread(report, f.Kind) {
			open = append(open, f)
		}
	}
	if err := svc.store.ReplaceStatsFindings(ctx, db.ID, open); err != nil {
		return err
	}
	if len(due) == 0 {
		return nil
	}
	if len(lines) > 20 {
		lines = append(lines[:20], fmt.Sprintf("and %d more", len(due)-20))
	}
	svc.telemetry.Emit(ctx, "STATS_PROBLEM", "statswatch", telemetry.Warn, &db.ID, strings.Join(lines, "\n"), nil)
	svc.send(ctx, due, &db.ID)
	return nil
}

func event(db *store.MonitoredDatabase, mappings map[string]store.TableMapping, f store.StatsFinding, seen string, now time.Time) notify.EventContext {
	name, group := f.Table, ""
	if name == "" {
		name = f.Subject
	}
	if name == "" {
		name = db.Name
	}
	label := f.Subject
	if label == "" {
		label = db.Name
	}
	if m, ok := mappings[f.Table]; ok {
		if m.BusinessLabel != "" && f.Subject == f.Table {
			label = m.BusinessLabel
		}
		if m.GroupID != nil {
			group = *m.GroupID
		}
	}
	return notify.EventContext{DatabaseID: db.ID, GroupID: group, Payload: notify.Payload{
		Event: notify.EventStatistics, Environment: db.Name, Category: "Optimizer statistics", TableLabel: label, TableRaw: name, ChangeType: f.Kind,
		Changes: []notify.ChangeField{{ColumnLabel: "Seen", NewValue: seen}, {ColumnLabel: "Expected", NewValue: f.Expected}}, Timestamp: now,
	}}
}

func due(w store.StatsWatch, set Settings, now time.Time) bool {
	return set.Enabled && (w.CheckedAt == nil || now.Sub(*w.CheckedAt) >= time.Duration(set.IntervalMinutes)*time.Minute || w.CheckedAt.After(now))
}

// RunDue checks every active database whose time has come.
func (svc *Service) RunDue(ctx context.Context) {
	dbs, err := svc.store.ListMonitoredDatabases(ctx)
	if err != nil {
		svc.telemetry.Emit(ctx, "STATS_CHECK_FAILED", "statswatch", telemetry.Error, nil, err.Error(), nil)
		return
	}
	for _, db := range dbs {
		w, err := svc.store.GetStatsWatch(ctx, db.ID)
		if err != nil || !db.IsActive || !due(w, parseSettings(db.EngineType, w.SettingsJSON), svc.now()) {
			continue
		}
		_ = svc.Check(ctx, db.ID) // written down by Check
	}
}
