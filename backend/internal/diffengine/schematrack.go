// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// trackSchema compares the structure the adapter just reported with the last
// stored baseline, records any differences, alerts, and advances the baseline.
// The very first scan of a database only stores the baseline (nothing to
// compare against, so nothing is reported). Failures here never fail the data
// scan: they are logged to System Health and retried at the next scan, because
// the baseline only advances once the changes are safely stored.
func (svc *Service) trackSchema(ctx context.Context, dbCfg *store.MonitoredDatabase, meta []adapters.TableMetadata) {
	databaseID := dbCfg.ID
	cur := ToSchema(meta)
	curJSON, err := json.Marshal(cur)
	if err != nil {
		return
	}

	prevJSON, ok, err := svc.store.GetSchemaBaseline(ctx, databaseID)
	if err != nil {
		svc.telemetry.Emit(ctx, "SCHEMA_TRACK_FAILED", "diffengine", telemetry.Warn, &databaseID, err.Error(), nil)
		return
	}
	if !ok {
		if err := svc.store.SaveSchemaBaseline(ctx, databaseID, string(curJSON)); err != nil {
			svc.telemetry.Emit(ctx, "SCHEMA_TRACK_FAILED", "diffengine", telemetry.Warn, &databaseID, err.Error(), nil)
		}
		return
	}
	if prevJSON == string(curJSON) {
		return
	}

	var prev []SchemaTable
	if err := json.Unmarshal([]byte(prevJSON), &prev); err != nil {
		// A corrupt baseline must not wedge detection forever: replace it.
		svc.telemetry.Emit(ctx, "SCHEMA_TRACK_FAILED", "diffengine", telemetry.Warn, &databaseID, "stored schema baseline unreadable, resetting: "+err.Error(), nil)
		_ = svc.store.SaveSchemaBaseline(ctx, databaseID, string(curJSON))
		return
	}

	changes := DiffSchemas(prev, cur)
	if len(changes) > 0 {
		now := time.Now().UTC()
		rows := make([]store.SchemaChangeRow, len(changes))
		for i, c := range changes {
			rows[i] = store.SchemaChangeRow{DatabaseID: databaseID, TableName: c.Table, Kind: c.Kind, ColumnName: c.Column, OldValue: c.Old, NewValue: c.New, DetectedAt: now}
		}
		if err := svc.store.InsertSchemaChanges(ctx, rows); err != nil {
			svc.telemetry.Emit(ctx, "SCHEMA_TRACK_FAILED", "diffengine", telemetry.Warn, &databaseID, err.Error(), nil)
			return // baseline NOT advanced: the next scan re-detects and retries
		}
		svc.telemetry.Emit(ctx, "SCHEMA_CHANGED", "diffengine", telemetry.Warn, &databaseID, fmt.Sprintf("%d schema change(s) detected in %s", len(changes), dbCfg.Name), nil)
		svc.alertSchemaChanges(ctx, dbCfg, changes, now)
	}

	if err := svc.store.SaveSchemaBaseline(ctx, databaseID, string(curJSON)); err != nil {
		svc.telemetry.Emit(ctx, "SCHEMA_TRACK_FAILED", "diffengine", telemetry.Warn, &databaseID, err.Error(), nil)
	}
}

// alertSchemaChanges sends one batched alert for all structure changes found
// in a scan. The change kind is used as the alert's change type, so alert
// rules can target e.g. COLUMN_DROPPED. Schema changes are never "expected".
func (svc *Service) alertSchemaChanges(ctx context.Context, dbCfg *store.MonitoredDatabase, changes []SchemaChange, at time.Time) {
	if svc.notify == nil {
		return
	}
	batch := make([]notify.EventContext, 0, len(changes))
	for _, c := range changes {
		label := c.Column
		if label == "" {
			label = "(table)"
		}
		batch = append(batch, notify.EventContext{
			DatabaseID: dbCfg.ID,
			Payload: notify.Payload{
				Event:       "FINDIFF_SCHEMA_CHANGED",
				Environment: dbCfg.Name,
				Category:    "Schema",
				TableLabel:  c.Table,
				TableRaw:    c.Table,
				ChangeType:  c.Kind,
				Changes:     []notify.ChangeField{{ColumnLabel: label, OldValue: c.Old, NewValue: c.New}},
				Timestamp:   at,
			},
		})
	}
	databaseID := dbCfg.ID
	svc.notify.DispatchBatch(ctx, batch, &databaseID)
}
