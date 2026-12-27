// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"time"

	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
)

// changeRecorder stores what one scan of one table finds. FinDiff's copy of a row and the event
// that reports its change are written together, so a scan that stops half-way (a dropped
// connection, a timeout, a restart) can never absorb a change without reporting it.
type changeRecorder struct {
	svc        *Service
	dbCfg      *store.MonitoredDatabase
	mapping    store.TableMapping
	snapshotID string
	baseline   bool   // the table's first scan: rows are learned, nothing is reported
	distrust   string // the snapshot whose quick checksum the first write makes wrong
	started    time.Time
	expected   *store.ExpectedChange
	looked     bool
	events     []store.DiffEvent
}

func (svc *Service) newRecorder(dbCfg *store.MonitoredDatabase, mapping store.TableMapping, snapshotID string, previous *store.Snapshot) *changeRecorder {
	r := &changeRecorder{svc: svc, dbCfg: dbCfg, mapping: mapping, snapshotID: snapshotID, baseline: previous == nil, started: time.Now().UTC()}
	if previous != nil {
		r.distrust = previous.ID
	}
	return r
}

// eventsFor turns diffs into events, marking those that fall in a declared expected-change window.
func (r *changeRecorder) eventsFor(ctx context.Context, diffs []RowDiff) []store.DiffEvent {
	if r.baseline || len(diffs) == 0 {
		return nil
	}
	if !r.looked {
		now := time.Now().UTC()
		since := now
		if last, err := r.svc.store.LastScanTimes(ctx, r.dbCfg.ID); err == nil && !last[r.mapping.RawTableName].IsZero() {
			since = last[r.mapping.RawTableName]
		}
		r.expected, _ = r.svc.store.FindActiveExpectedChange(ctx, r.dbCfg.ID, r.mapping.RawTableName, since, now)
		r.looked = true
	}
	now := time.Now().UTC()
	events := make([]store.DiffEvent, len(diffs))
	for i, d := range diffs {
		events[i] = store.DiffEvent{
			ID:               store.NewOrderedID(),
			DatabaseID:       r.dbCfg.ID,
			TableName:        r.mapping.RawTableName,
			CategoryPosition: r.mapping.CategoryPosition,
			ChangeType:       d.ChangeType,
			RowPrimaryKey:    d.RowKey,
			OldValuesJSON:    withoutColumnsJSON(d.OldValuesJSON, r.mapping.IgnoredColumns),
			NewValuesJSON:    d.NewValuesJSON,
			DetectedAt:       now,
		}
		if r.expected != nil {
			events[i].Expected = true
			events[i].ExpectedChangeID = r.expected.ID
		}
	}
	return events
}

// save writes the new state of rows, forgets deleted ones and records the diffs, all or nothing.
func (r *changeRecorder) save(ctx context.Context, rows []store.SnapshotRow, deletedKeys []string, diffs []RowDiff) error {
	states := make([]store.RowState, len(rows))
	for i, row := range rows {
		states[i] = store.RowState{
			DatabaseID: r.dbCfg.ID, TableName: r.mapping.RawTableName,
			RowKey: row.RowKey, RowHash: row.RowHash, RowDataJSON: row.RowDataJSON,
			LastSeenSnapshotID: r.snapshotID,
		}
	}
	return r.write(ctx, store.RowChanges{Rows: states, DeletedKeys: deletedKeys}, diffs)
}

// write stores one portion of changes together with the events for diffs.
func (r *changeRecorder) write(ctx context.Context, ch store.RowChanges, diffs []RowDiff) error {
	ch.Events, ch.Distrust = r.eventsFor(ctx, diffs), r.distrust
	if err := r.svc.store.ApplyRowChanges(ctx, r.dbCfg.ID, r.mapping.RawTableName, ch); err != nil {
		return err
	}
	r.distrust = ""
	r.events = append(r.events, ch.Events...)
	return nil
}

// announceTimeout bounds telling people about changes that are already stored.
const announceTimeout = 2 * time.Minute

// announce tells live clients and alert channels about the recorded events, and returns how many
// there are. It also runs after a failed scan: what was recorded is real.
func (r *changeRecorder) announce(ctx context.Context) int {
	if len(r.events) == 0 {
		return 0
	}
	svc := r.svc
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), announceTimeout)
	defer cancel()

	if r.expected != nil {
		_ = svc.store.MarkExpectedChangeMatched(ctx, r.expected.ID)
	}
	if svc.broadcast != nil {
		for _, e := range r.events {
			svc.broadcast.Broadcast(e)
		}
	}
	// Planned work (a declared expected-change window) is not an anomaly.
	if r.expected == nil {
		svc.checkAnomalies(ctx, r.dbCfg, r.mapping, len(r.events), r.started)
	}
	if svc.notify == nil {
		return len(r.events)
	}

	labels := svc.loadColumnLabels(ctx, r.mapping.ID)
	tableLabel := r.mapping.BusinessLabel
	if tableLabel == "" {
		tableLabel = r.mapping.RawTableName
	}
	groupID := ""
	if r.mapping.GroupID != nil {
		groupID = *r.mapping.GroupID
	}
	batch := make([]notify.EventContext, len(r.events))
	for i, e := range r.events {
		batch[i] = notify.EventContext{
			Payload:    notify.BuildPayload(e, r.dbCfg.Name, tableLabel, labels),
			DatabaseID: r.dbCfg.ID,
			GroupID:    groupID,
			Expected:   e.Expected,
		}
	}
	// One dispatch for the whole table scan: channels get a single batched message instead of
	// one per changed row.
	svc.notify.DispatchBatch(ctx, batch, &r.dbCfg.ID)
	return len(r.events)
}
