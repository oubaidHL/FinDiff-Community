// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"fmt"
	"time"

	"github.com/networkini/findiff/backend/internal/anomaly"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

const (
	anomalyLookback = 30 * 24 * time.Hour
	// anomalyCooldown stops one incident (e.g. a bulk load running over several
	// scans) from producing an alert on every scan.
	anomalyCooldown = time.Hour
)

// checkAnomalies compares this scan's batch for one table with the table's own
// recent history. History is everything before batchStart, so the batch being
// judged never counts toward its own baseline. Failures only log: anomaly
// detection must never break a scan.
func (svc *Service) checkAnomalies(ctx context.Context, dbCfg *store.MonitoredDatabase, mapping store.TableMapping, batchSize int, batchStart time.Time) {
	databaseID := dbCfg.ID
	buckets, err := svc.store.EventMinuteBuckets(ctx, databaseID, mapping.RawTableName, batchStart.Add(-anomalyLookback), batchStart)
	if err != nil {
		svc.telemetry.Emit(ctx, "ANOMALY_CHECK_FAILED", "diffengine", telemetry.Warn, &databaseID, err.Error(), nil)
		return
	}
	minutes := make([]anomaly.Minute, len(buckets))
	for i, b := range buckets {
		minutes[i] = anomaly.Minute{At: b.At, Count: b.Count}
	}

	findings := anomaly.Evaluate(anomaly.ClusterBatches(minutes), anomaly.Batch{Start: batchStart, Size: batchSize})
	for _, f := range findings {
		if last, ok, err := svc.store.LastAnomalyAt(ctx, databaseID, mapping.RawTableName, f.Kind); err == nil && ok && batchStart.Sub(last) < anomalyCooldown {
			continue
		}
		row := store.AnomalyRow{DatabaseID: databaseID, TableName: mapping.RawTableName, Kind: f.Kind, Observed: f.Observed, Typical: f.Typical, Detail: f.Detail, DetectedAt: batchStart}
		if err := svc.store.InsertAnomaly(ctx, row); err != nil {
			svc.telemetry.Emit(ctx, "ANOMALY_CHECK_FAILED", "diffengine", telemetry.Warn, &databaseID, err.Error(), nil)
			continue
		}
		svc.telemetry.Emit(ctx, "ANOMALY_DETECTED", "diffengine", telemetry.Warn, &databaseID, fmt.Sprintf("%s on %s: %s", f.Kind, mapping.RawTableName, f.Detail), nil)
		svc.alertAnomaly(ctx, dbCfg, mapping, f, batchStart)
	}
}

func (svc *Service) alertAnomaly(ctx context.Context, dbCfg *store.MonitoredDatabase, mapping store.TableMapping, f anomaly.Finding, at time.Time) {
	if svc.notify == nil {
		return
	}
	label := mapping.BusinessLabel
	if label == "" {
		label = mapping.RawTableName
	}
	groupID := ""
	if mapping.GroupID != nil {
		groupID = *mapping.GroupID
	}
	databaseID := dbCfg.ID
	svc.notify.DispatchBatch(ctx, []notify.EventContext{{
		DatabaseID: databaseID,
		GroupID:    groupID,
		Payload: notify.Payload{
			Event:       "FINDIFF_ANOMALY",
			Environment: dbCfg.Name,
			Category:    mapping.CategoryPosition,
			TableLabel:  label,
			TableRaw:    mapping.RawTableName,
			ChangeType:  f.Kind,
			Changes:     []notify.ChangeField{{ColumnLabel: "Unusual activity", NewValue: f.Detail}},
			Timestamp:   at,
		},
	}}, &databaseID)
}
