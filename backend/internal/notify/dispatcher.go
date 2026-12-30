// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

type Dispatcher struct {
	store     *store.Store
	box       *crypto.Box
	telemetry *telemetry.Recorder
	client    *http.Client
}

func NewDispatcher(s *store.Store, box *crypto.Box, rec *telemetry.Recorder) *Dispatcher {
	return &Dispatcher{store: s, box: box, telemetry: rec, client: &http.Client{Timeout: 10 * time.Second}}
}

func (d *Dispatcher) LoadChannels(ctx context.Context) ([]ChannelConfig, error) {
	raw, ok, err := d.store.GetSetting(ctx, SettingsKeyChannels)
	if err != nil {
		return nil, err
	}
	if !ok || raw == "" {
		return []ChannelConfig{}, nil
	}
	var channels []ChannelConfig
	if err := json.Unmarshal([]byte(raw), &channels); err != nil {
		return nil, fmt.Errorf("parsing notification_channels setting: %w", err)
	}
	return channels, nil
}

func (d *Dispatcher) SaveChannels(ctx context.Context, channels []ChannelConfig) error {
	raw, err := json.Marshal(channels)
	if err != nil {
		return fmt.Errorf("encoding notification_channels: %w", err)
	}
	return d.store.SetSetting(ctx, SettingsKeyChannels, string(raw))
}

// DispatchBatch routes a set of events (normally one table's changes from one
// scan) to channels and sends each channel ONE message for its share, instead
// of one message per event. Routing follows AlertRule semantics (see
// rules.go); channels with digest delivery have the events queued instead.
// A failure on one channel never stops the others, and every outcome is
// recorded to telemetry so delivery problems show up in System Health.
func (d *Dispatcher) DispatchBatch(ctx context.Context, events []EventContext, databaseID *string) {
	if len(events) == 0 {
		return
	}
	channels, err := d.LoadChannels(ctx)
	if err != nil {
		d.telemetry.Emit(ctx, "WEBHOOK_FAILED", "notify", telemetry.Error, databaseID, "failed to load notification channels: "+err.Error(), nil)
		return
	}
	rules, err := d.LoadRules(ctx)
	if err != nil {
		d.telemetry.Emit(ctx, "WEBHOOK_FAILED", "notify", telemetry.Error, databaseID, "failed to load alert rules: "+err.Error(), nil)
		return
	}

	byID := map[string]ChannelConfig{}
	var enabled []string
	for _, ch := range channels {
		if ch.Enabled {
			byID[ch.ID] = ch
			enabled = append(enabled, ch.ID)
		}
	}

	perChannel := map[string][]Payload{}
	var order []string
	for _, ev := range events {
		for _, id := range routeEvent(ev, rules, enabled) {
			if _, seen := perChannel[id]; !seen {
				order = append(order, id)
			}
			perChannel[id] = append(perChannel[id], ev.Payload)
		}
	}

	for _, id := range order {
		ch := byID[id]
		if ch.isIncidentTool() {
			// Informational messages (the AI daily summary) must never open an
			// incident or page the on-call; incident tools only get real alerts.
			perChannel[id] = withoutInformational(perChannel[id])
			if len(perChannel[id]) == 0 {
				continue
			}
		}
		if ch.isDigest() {
			d.enqueueDigest(ctx, ch, perChannel[id], databaseID)
			continue
		}
		d.sendAndRecord(ctx, ch, perChannel[id], databaseID)
	}
}

func (d *Dispatcher) enqueueDigest(ctx context.Context, ch ChannelConfig, payloads []Payload, databaseID *string) {
	for _, p := range payloads {
		raw, err := json.Marshal(p)
		if err == nil {
			err = d.store.EnqueueDigestItem(ctx, ch.ID, string(raw))
		}
		if err != nil {
			d.telemetry.Emit(ctx, "WEBHOOK_FAILED", "notify", telemetry.Error, databaseID, "could not queue digest item for "+ch.Name+": "+err.Error(), nil)
			return
		}
	}
}

// FlushDigests sends each digest channel its queued alerts as a single
// message and clears them. Rows are deleted only after a successful send, so a
// failed delivery is retried at the next flush rather than lost. Returns the
// number of alerts delivered.
func (d *Dispatcher) FlushDigests(ctx context.Context) (int, error) {
	channels, err := d.LoadChannels(ctx)
	if err != nil {
		return 0, err
	}
	delivered := 0
	for _, ch := range channels {
		if !ch.isDigest() {
			continue
		}
		items, err := d.store.ListDigestItems(ctx, ch.ID)
		if err != nil {
			return delivered, err
		}
		if len(items) == 0 {
			continue
		}
		if !ch.Enabled {
			continue // keep the queue; it flushes once the channel is re-enabled
		}

		payloads := make([]Payload, 0, len(items))
		ids := make([]string, 0, len(items))
		for _, it := range items {
			var p Payload
			ids = append(ids, it.ID)
			if json.Unmarshal([]byte(it.PayloadJSON), &p) == nil {
				payloads = append(payloads, p)
			}
		}
		if len(payloads) > 0 {
			if err := d.send(ctx, ch, payloads); err != nil {
				d.telemetry.Emit(ctx, "DIGEST_FAILED", "notify", telemetry.Error, nil, fmt.Sprintf("digest for %s failed (%d alerts kept for retry): %v", ch.Name, len(payloads), err), map[string]interface{}{"channel": ch.Name})
				continue
			}
			delivered += len(payloads)
			d.telemetry.Emit(ctx, "DIGEST_SENT", "notify", telemetry.Info, nil, fmt.Sprintf("sent digest of %d alerts to %s", len(payloads), ch.Name), map[string]interface{}{"channel": ch.Name})
		}
		if err := d.store.DeleteDigestItems(ctx, ids); err != nil {
			return delivered, err
		}
	}
	return delivered, nil
}

// SendTest sends one payload to one channel config without touching the
// persisted channel list — used by the Settings "Test" button, which must
// never accidentally save a half-filled draft as a real channel.
func (d *Dispatcher) SendTest(ctx context.Context, ch ChannelConfig, payload Payload) error {
	return d.send(ctx, ch, []Payload{payload})
}

func (d *Dispatcher) sendAndRecord(ctx context.Context, ch ChannelConfig, payloads []Payload, databaseID *string) {
	err := d.send(ctx, ch, payloads)

	first := payloads[0]
	meta := map[string]interface{}{"channel": ch.Name, "type": ch.Type, "table": first.TableRaw, "events": len(payloads)}
	if err != nil {
		d.telemetry.Emit(ctx, "WEBHOOK_FAILED", "notify", telemetry.Error, databaseID, err.Error(), meta)
		return
	}
	msg := fmt.Sprintf("sent %s notification to %s", first.ChangeType, ch.Name)
	if len(payloads) > 1 {
		msg = fmt.Sprintf("sent %d %s changes to %s", len(payloads), first.TableRaw, ch.Name)
	}
	d.telemetry.Emit(ctx, "WEBHOOK_SENT", "notify", telemetry.Info, databaseID, msg, meta)
}

func (d *Dispatcher) send(ctx context.Context, ch ChannelConfig, payloads []Payload) error {
	if len(payloads) == 0 {
		return nil
	}
	switch ch.Type {
	case "slack":
		return d.sendSlack(ctx, ch, payloads)
	case "teams":
		return d.sendTeams(ctx, ch, payloads)
	case "smtp":
		return d.sendSMTP(ch, payloads)
	case "generic_http":
		return d.sendGenericHTTP(ctx, ch, payloads)
	case "pagerduty":
		return d.sendPagerDuty(ctx, ch, payloads)
	case "opsgenie":
		return d.sendOpsgenie(ctx, ch, payloads)
	default:
		return fmt.Errorf("unknown channel type %q", ch.Type)
	}
}

// withoutInformational drops payloads that are reports rather than alerts.
func withoutInformational(payloads []Payload) []Payload {
	out := make([]Payload, 0, len(payloads))
	for _, p := range payloads {
		if p.Event != EventDailySummary && p.Event != EventNotice && p.Event != EventStatistics {
			out = append(out, p)
		}
	}
	return out
}
