// SPDX-License-Identifier: AGPL-3.0-only

// Package dailysummary writes a plain-language digest of the last day's
// changes with the configured AI provider and sends it through the alert
// channels. It is off by default: it pushes data to an LLM on a schedule, so an
// admin must opt in, and cell values are withheld unless separately enabled.
package dailysummary

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

const (
	SettingsKeyConfig = "ai_daily_summary"
	SettingsKeyState  = "ai_daily_summary_state"

	window          = 24 * time.Hour
	maxSampleEvents = 200 // fetched; the prompt builder caps what is actually sent
	retryAfter      = time.Hour

	// PayloadEvent marks summary payloads so channel formatters can render them
	// as prose instead of as a table of column changes.
	PayloadEvent = notify.EventDailySummary
	ChangeType   = "AI_DAILY_SUMMARY"
)

// ErrNothingToReport is returned when a database had no activity in the window.
var ErrNothingToReport = errors.New("no changes in the last 24 hours")

type Config struct {
	Enabled       bool   `json:"enabled"`
	IncludeValues bool   `json:"include_values"` // send actual cell values to the AI provider
	Language      string `json:"language"`       // "en" or "fr"
	Hour          int    `json:"hour"`           // local server hour, 0-23, of the daily run
}

func DefaultConfig() Config {
	return Config{Enabled: false, IncludeValues: false, Language: "en", Hour: 8}
}

// State remembers, per database, the day a summary was last sent, plus the last
// failure, so a restart never repeats a day's summary and a failing provider is
// retried hourly rather than every tick.
type State struct {
	LastSentDate map[string]string `json:"last_sent_date"` // databaseID -> YYYY-MM-DD
	LastFailure  map[string]string `json:"last_failure"`   // databaseID -> RFC3339
}

type Service struct {
	store     *store.Store
	ai        *ai.Service
	notify    *notify.Dispatcher
	telemetry *telemetry.Recorder
	now       func() time.Time
}

func New(s *store.Store, a *ai.Service, n *notify.Dispatcher, rec *telemetry.Recorder) *Service {
	return &Service{store: s, ai: a, notify: n, telemetry: rec, now: time.Now}
}

func (svc *Service) LoadConfig(ctx context.Context) (Config, error) {
	cfg := DefaultConfig()
	raw, ok, err := svc.store.GetSetting(ctx, SettingsKeyConfig)
	if err != nil || !ok || raw == "" {
		return cfg, err
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return DefaultConfig(), fmt.Errorf("parsing %s: %w", SettingsKeyConfig, err)
	}
	return normalize(cfg), nil
}

func normalize(c Config) Config {
	if c.Language != "fr" {
		c.Language = "en"
	}
	if c.Hour < 0 || c.Hour > 23 {
		c.Hour = 8
	}
	return c
}

func (svc *Service) SaveConfig(ctx context.Context, cfg Config) error {
	raw, err := json.Marshal(normalize(cfg))
	if err != nil {
		return err
	}
	return svc.store.SetSetting(ctx, SettingsKeyConfig, string(raw))
}

func (svc *Service) loadState(ctx context.Context) State {
	st := State{LastSentDate: map[string]string{}, LastFailure: map[string]string{}}
	if raw, ok, _ := svc.store.GetSetting(ctx, SettingsKeyState); ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	if st.LastSentDate == nil {
		st.LastSentDate = map[string]string{}
	}
	if st.LastFailure == nil {
		st.LastFailure = map[string]string{}
	}
	return st
}

func (svc *Service) saveState(ctx context.Context, st State) {
	if raw, err := json.Marshal(st); err == nil {
		_ = svc.store.SetSetting(ctx, SettingsKeyState, string(raw))
	}
}

// Due decides whether a database's summary should be produced now. It runs at
// the first tick at or after the configured hour, at most once per calendar
// day, and after a failure waits an hour before trying again.
func Due(cfg Config, st State, databaseID string, now time.Time) bool {
	if !cfg.Enabled || now.Hour() < cfg.Hour {
		return false
	}
	if st.LastSentDate[databaseID] == now.Format("2006-01-02") {
		return false
	}
	if f, ok := st.LastFailure[databaseID]; ok {
		if t, err := time.Parse(time.RFC3339, f); err == nil && now.Sub(t) < retryAfter {
			return false
		}
	}
	return true
}

// Build collects the last 24 hours of activity for one database. It returns
// ErrNothingToReport when there is none, so quiet days send nothing.
func (svc *Service) Build(ctx context.Context, databaseID string, cfg Config) (ai.SummaryInput, error) {
	db, err := svc.store.GetMonitoredDatabase(ctx, databaseID)
	if err != nil {
		return ai.SummaryInput{}, err
	}
	if db == nil {
		return ai.SummaryInput{}, fmt.Errorf("monitored database %s not found", databaseID)
	}
	to := svc.now().UTC()
	from := to.Add(-window)

	filter := store.DiffEventFilter{DatabaseID: databaseID, From: &from, To: &to}
	total, err := svc.store.CountDiffEvents(ctx, filter)
	if err != nil {
		return ai.SummaryInput{}, err
	}
	expectedFlag := true
	expectedTotal, _ := svc.store.CountDiffEvents(ctx, store.DiffEventFilter{DatabaseID: databaseID, From: &from, To: &to, Expected: &expectedFlag})

	changes, _ := svc.store.ListSchemaChanges(ctx, store.SchemaChangeFilter{DatabaseID: databaseID, From: &from, To: &to, Limit: 50})
	anomalies, _ := svc.store.ListAnomalies(ctx, store.AnomalyFilter{DatabaseID: databaseID, Limit: 50})

	if total == 0 && len(changes) == 0 {
		return ai.SummaryInput{}, ErrNothingToReport
	}

	// table -> group name
	groupNames := map[string]string{}
	if groups, err := svc.store.ListTableGroups(ctx, databaseID); err == nil {
		byID := map[string]string{}
		for _, g := range groups {
			byID[g.ID] = g.Name
		}
		if maps, err := svc.store.ListMonitoredTableMappings(ctx, databaseID); err == nil {
			for _, m := range maps {
				if m.GroupID != nil {
					groupNames[m.RawTableName] = byID[*m.GroupID]
				}
			}
		}
	}

	filter.Limit = maxSampleEvents
	events, err := svc.store.ListDiffEvents(ctx, filter)
	if err != nil {
		return ai.SummaryInput{}, err
	}

	in := ai.SummaryInput{Environment: db.Name, From: from, To: to, TotalEvents: int(total), ExpectedEvents: int(expectedTotal), IncludeValues: cfg.IncludeValues, Language: cfg.Language}
	// Counted over the whole day: the sample below only holds the newest events.
	perTable, err := svc.store.CountDiffEventsByTable(ctx, filter)
	if err != nil {
		return ai.SummaryInput{}, err
	}
	for _, c := range perTable {
		in.Tables = append(in.Tables, ai.SummaryTableCount{Table: c.TableName, Group: groupNames[c.TableName], Inserts: c.Inserts, Updates: c.Updates, Deletes: c.Deletes})
	}
	for _, e := range events {
		in.Sample = append(in.Sample, ai.SummaryEvent{At: e.DetectedAt, Table: e.TableName, Group: groupNames[e.TableName], ChangeType: e.ChangeType, OldValuesJSON: e.OldValuesJSON, NewValuesJSON: e.NewValuesJSON, Expected: e.Expected})
	}
	for _, c := range changes {
		target := c.TableName
		if c.ColumnName != "" {
			target += "." + c.ColumnName
		}
		in.SchemaChanges = append(in.SchemaChanges, c.Kind+" "+target)
	}
	for _, a := range anomalies {
		if a.DetectedAt.After(from) {
			in.Anomalies = append(in.Anomalies, a.TableName+": "+a.Detail)
		}
	}
	return in, nil
}

// Generate builds the input and asks the model for the summary text.
func (svc *Service) Generate(ctx context.Context, databaseID string, cfg Config) (string, error) {
	in, err := svc.Build(ctx, databaseID, cfg)
	if err != nil {
		return "", err
	}
	return svc.ai.Summarize(ctx, in)
}

// Send delivers a summary through the alert channels/rules.
func (svc *Service) Send(ctx context.Context, databaseID, text string) {
	name := databaseID
	if d, err := svc.store.GetMonitoredDatabase(ctx, databaseID); err == nil && d != nil {
		name = d.Name
	}
	id := databaseID
	svc.notify.DispatchBatch(ctx, []notify.EventContext{{
		DatabaseID: databaseID,
		Payload: notify.Payload{
			Event: PayloadEvent, Environment: name, Category: "Daily summary",
			TableLabel: name, TableRaw: name, ChangeType: ChangeType,
			Changes:   []notify.ChangeField{{ColumnLabel: "Summary", NewValue: text}},
			Timestamp: svc.now().UTC(),
		},
	}}, &id)
}

// RunDue is the scheduler entry point: it produces and sends the summary for
// every active database that is due.
func (svc *Service) RunDue(ctx context.Context) {
	cfg, err := svc.LoadConfig(ctx)
	if err != nil || !cfg.Enabled {
		return
	}
	dbs, err := svc.store.ListMonitoredDatabases(ctx)
	if err != nil {
		return
	}
	st := svc.loadState(ctx)
	now := svc.now()
	for _, db := range dbs {
		if !db.IsActive || !Due(cfg, st, db.ID, now) {
			continue
		}
		dbID := db.ID
		text, err := svc.Generate(ctx, dbID, cfg)
		switch {
		case errors.Is(err, ErrNothingToReport):
			st.LastSentDate[dbID] = now.Format("2006-01-02") // a quiet day is a done day
			delete(st.LastFailure, dbID)
		case err != nil:
			st.LastFailure[dbID] = now.Format(time.RFC3339)
			svc.telemetry.Emit(ctx, "AI_SUMMARY_FAILED", "dailysummary", telemetry.Warn, &dbID, fmt.Sprintf("daily summary for %s failed (will retry in an hour): %v", db.Name, err), nil)
		default:
			svc.Send(ctx, dbID, text)
			st.LastSentDate[dbID] = now.Format("2006-01-02")
			delete(st.LastFailure, dbID)
			svc.telemetry.Emit(ctx, "AI_SUMMARY_SENT", "dailysummary", telemetry.Info, &dbID, "daily summary sent for "+db.Name, nil)
		}
		svc.saveState(ctx, st) // after each database, so a crash can't repeat one that was already sent
	}
}
