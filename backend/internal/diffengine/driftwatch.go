// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

const (
	DriftStatusPending = "PENDING"
	DriftStatusOK      = "OK"
	DriftStatusDrift   = "DRIFT"
	DriftStatusError   = "ERROR"

	DriftAlertDetected = "DRIFT_DETECTED"
	DriftAlertChanged  = "DRIFT_CHANGED"
	DriftAlertResolved = "DRIFT_RESOLVED"
	DriftAlertFailed   = "DRIFT_CHECK_FAILED"

	driftRunTimeout = 5 * time.Minute
)

// decideDriftAlert is the whole alerting policy of a scheduled drift check, as
// a pure function. It alerts on *transitions*, never on every run:
//   - drift appears or its content changes  -> DETECTED / CHANGED (once per distinct drift)
//   - the same drift persists               -> nothing
//   - drift that was alerted goes away      -> RESOLVED
//   - the check starts failing              -> FAILED, once (not on every failed run)
//
// alertedSig is the signature of the drift last alerted on; it survives a
// failing run so recovery doesn't re-alert drift that was already reported.
func decideDriftAlert(prevStatus, prevAlertedSig, newStatus, newSig string) (alert, alertedSig string) {
	switch newStatus {
	case DriftStatusDrift:
		if newSig == prevAlertedSig {
			return "", prevAlertedSig
		}
		if prevAlertedSig == "" {
			return DriftAlertDetected, newSig
		}
		return DriftAlertChanged, newSig
	case DriftStatusOK:
		if prevAlertedSig != "" {
			return DriftAlertResolved, ""
		}
		return "", ""
	case DriftStatusError:
		if prevStatus != DriftStatusError {
			return DriftAlertFailed, prevAlertedSig
		}
		return "", prevAlertedSig
	}
	return "", prevAlertedSig
}

func driftDue(w store.DriftWatch, now time.Time) bool {
	if !w.Enabled {
		return false
	}
	if w.LastRunAt == nil {
		return true
	}
	return !now.Before(w.LastRunAt.Add(time.Duration(w.IntervalMinutes) * time.Minute))
}

// RunDueDriftWatches runs every enabled watch whose interval has elapsed. It is
// called by the scheduler every minute; a run that is still in progress makes
// the next tick a no-op instead of piling up concurrent full-table comparisons.
func (svc *Service) RunDueDriftWatches(ctx context.Context) {
	if !svc.driftMu.TryLock() {
		return
	}
	defer svc.driftMu.Unlock()

	watches, err := svc.store.ListDriftWatches(ctx)
	if err != nil {
		svc.telemetry.Emit(ctx, "DRIFT_CHECK_FAILED", "diffengine", telemetry.Error, nil, "could not list drift watches: "+err.Error(), nil)
		return
	}
	now := time.Now().UTC()
	for _, w := range watches {
		if driftDue(w, now) {
			svc.runDriftWatchLocked(ctx, w)
		}
	}
}

// RunDriftWatchNow runs one watch immediately (the "Run now" button).
func (svc *Service) RunDriftWatchNow(ctx context.Context, id string) (*store.DriftWatch, error) {
	w, err := svc.store.GetDriftWatch(ctx, id)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, fmt.Errorf("drift watch %s not found", id)
	}
	svc.driftMu.Lock()
	defer svc.driftMu.Unlock()
	svc.runDriftWatchLocked(ctx, *w)
	return svc.store.GetDriftWatch(ctx, id)
}

func (svc *Service) runDriftWatchLocked(ctx context.Context, w store.DriftWatch) {
	ctx, cancel := context.WithTimeout(ctx, driftRunTimeout)
	defer cancel()
	now := time.Now().UTC()

	status, sig, errMsg := DriftStatusOK, "", ""
	var summary DriftSummary
	drifts, err := svc.CompareDatabases(ctx, w.DatabaseAID, w.DatabaseBID)
	if err != nil {
		status, errMsg = DriftStatusError, err.Error()
	} else {
		summary, sig = SummarizeDrift(drifts)
		switch {
		case summary.Total > 0:
			status = DriftStatusDrift
		case !slices.ContainsFunc(drifts, func(d TableDrift) bool { return d.OnlyMonitoredIn == "" }):
			status, errMsg = DriftStatusError, "nothing was compared: no table is monitored in both databases"
		case len(summary.Tables) > 0:
			// No difference found, but some table could not be read: that is not "they match".
			status, errMsg = DriftStatusError, fmt.Sprintf("%s could not be compared: %s", summary.Tables[0].Table, summary.Tables[0].Error)
		}
	}

	alert, alertedSig := decideDriftAlert(w.LastStatus, w.LastAlertedSignature, status, sig)
	summaryJSON, _ := json.Marshal(summary)
	if err := svc.store.RecordDriftRun(ctx, w.ID, status, summary.Total, string(summaryJSON), errMsg, alertedSig, now); err != nil {
		svc.telemetry.Emit(ctx, "DRIFT_CHECK_FAILED", "diffengine", telemetry.Error, nil, "could not record drift run: "+err.Error(), nil)
		return
	}

	switch status {
	case DriftStatusError:
		svc.telemetry.Emit(ctx, "DRIFT_CHECK_FAILED", "diffengine", telemetry.Error, nil, fmt.Sprintf("drift check %q failed: %s", w.Name, errMsg), nil)
	case DriftStatusDrift:
		svc.telemetry.Emit(ctx, "DRIFT_DETECTED", "diffengine", telemetry.Warn, nil, fmt.Sprintf("drift check %q: %d difference(s) between the two databases", w.Name, summary.Total), nil)
	default:
		svc.telemetry.Emit(ctx, "DRIFT_CHECK_OK", "diffengine", telemetry.Info, nil, fmt.Sprintf("drift check %q: databases match", w.Name), nil)
	}
	if alert != "" {
		svc.alertDrift(ctx, w, alert, summary, errMsg, now)
	}
}

func (svc *Service) alertDrift(ctx context.Context, w store.DriftWatch, kind string, summary DriftSummary, errMsg string, at time.Time) {
	if svc.notify == nil {
		return
	}
	nameOf := func(id string) string {
		if d, err := svc.store.GetMonitoredDatabase(ctx, id); err == nil && d != nil {
			return d.Name
		}
		return id
	}
	a, b := nameOf(w.DatabaseAID), nameOf(w.DatabaseBID)
	env := a + " vs " + b

	base := notify.Payload{Event: "FINDIFF_DRIFT", Environment: env, Category: "Drift", ChangeType: kind, Timestamp: at}
	var batch []notify.EventContext
	add := func(p notify.Payload) {
		batch = append(batch, notify.EventContext{DatabaseID: w.DatabaseAID, Payload: p})
	}

	switch kind {
	case DriftAlertDetected, DriftAlertChanged:
		for _, t := range summary.Tables {
			p := base
			p.TableLabel, p.TableRaw = t.Table, t.Table
			if t.Error != "" {
				p.Changes = []notify.ChangeField{{ColumnLabel: "Comparison error", NewValue: t.Error}}
			} else {
				p.Changes = []notify.ChangeField{
					{ColumnLabel: "Rows missing in " + a, NewValue: fmt.Sprint(t.MissingInA)},
					{ColumnLabel: "Rows missing in " + b, NewValue: fmt.Sprint(t.MissingInB)},
					{ColumnLabel: "Rows with different values", NewValue: fmt.Sprint(t.Differs)},
				}
			}
			add(p)
		}
	case DriftAlertResolved:
		p := base
		p.TableLabel, p.TableRaw = w.Name, w.Name
		p.Changes = []notify.ChangeField{{ColumnLabel: "Result", NewValue: "The two databases match again"}}
		add(p)
	case DriftAlertFailed:
		p := base
		p.TableLabel, p.TableRaw = w.Name, w.Name
		p.Changes = []notify.ChangeField{{ColumnLabel: "Check failed", NewValue: errMsg}}
		add(p)
	}
	if len(batch) > 0 {
		databaseID := w.DatabaseAID
		svc.notify.DispatchBatch(ctx, batch, &databaseID)
	}
}
