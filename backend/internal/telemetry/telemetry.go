// SPDX-License-Identifier: AGPL-3.0-only

// Package telemetry is the single entry point every other module uses to
// record what happened — connection failures, job outcomes, webhook
// deliveries, auth attempts, import results. It exists so that when the AI
// diagnostic module is built (Sprint 4), it has one consistent, queryable
// trail of the whole app's health to reason over, not just data diffs.
package telemetry

import (
	"context"
	"encoding/json"
	"log"

	"github.com/networkini/findiff/backend/internal/store"
)

type Severity string

const (
	Info  Severity = "INFO"
	Warn  Severity = "WARN"
	Error Severity = "ERROR"
)

type Recorder struct {
	store *store.Store
}

func New(s *store.Store) *Recorder {
	return &Recorder{store: s}
}

// Emit records one app_events row. Metadata is optional structured context
// (e.g. {"error": "connection refused"}); it's marshaled to JSON here so
// callers just pass a plain map. A telemetry write failure is logged, never
// propagated — instrumentation must not be able to break the feature it's
// observing.
func (r *Recorder) Emit(ctx context.Context, eventType, sourceModule string, severity Severity, databaseID *string, message string, metadata map[string]interface{}) {
	var metaJSON string
	if metadata != nil {
		if b, err := json.Marshal(metadata); err == nil {
			metaJSON = string(b)
		}
	}

	// "The scan timed out" must be recorded although the scan's context is over.
	err := r.store.InsertAppEvent(context.WithoutCancel(ctx), store.AppEvent{
		EventType:    eventType,
		SourceModule: sourceModule,
		Severity:     string(severity),
		DatabaseID:   databaseID,
		Message:      message,
		MetadataJSON: metaJSON,
	})
	if err != nil {
		log.Printf("telemetry: failed to record event %s from %s: %v", eventType, sourceModule, err)
	}
}
