// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const (
	defaultPagerDutyURL = "https://events.pagerduty.com/v2/enqueue"
	defaultOpsgenieURL  = "https://api.opsgenie.com/v2/alerts"
)

func (d *Dispatcher) decryptAPIKey(ch ChannelConfig) (string, error) {
	if ch.APIKeyEncrypted == "" {
		return "", fmt.Errorf("%s channel %q has no API key configured", ch.Type, ch.Name)
	}
	key, err := d.box.Decrypt(ch.APIKeyEncrypted)
	if err != nil {
		return "", fmt.Errorf("decrypting %s API key: %w", ch.Type, err)
	}
	return key, nil
}

func incidentDetails(payloads []Payload) map[string]interface{} {
	counts := map[string]interface{}{}
	for _, tc := range summarizeByTable(payloads) {
		counts[tc.raw] = describeCounts(tc.byType)
	}
	return map[string]interface{}{"changes_by_table": counts, "total_changes": len(payloads)}
}

// sendPagerDuty triggers an incident through the Events API v2. The dedup_key
// makes repeated alerts for the same table fold into one open incident.
func (d *Dispatcher) sendPagerDuty(ctx context.Context, ch ChannelConfig, payloads []Payload) error {
	key, err := d.decryptAPIKey(ch)
	if err != nil {
		return err
	}
	url := ch.EndpointURL
	if url == "" {
		url = defaultPagerDutyURL
	}
	first := payloads[0]
	body, err := json.Marshal(map[string]interface{}{
		"routing_key":  key,
		"event_action": "trigger",
		"dedup_key":    dedupKey(payloads),
		"payload": map[string]interface{}{
			"summary":        truncate("FinDiff: "+batchTitle(payloads)+" ("+first.Environment+")", 1024),
			"source":         "findiff:" + first.Environment,
			"severity":       "warning",
			"component":      first.TableRaw,
			"group":          first.Category,
			"timestamp":      first.Timestamp.UTC().Format("2006-01-02T15:04:05.000Z07:00"),
			"custom_details": incidentDetails(payloads),
		},
	})
	if err != nil {
		return fmt.Errorf("encoding pagerduty event: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("the webhook address is not valid: %w", withoutURL(err))
	}
	req.Header.Set("Content-Type", "application/json")
	return d.doAndCheck(req)
}

// sendOpsgenie creates an alert; the alias dedups repeats into one alert.
func (d *Dispatcher) sendOpsgenie(ctx context.Context, ch ChannelConfig, payloads []Payload) error {
	key, err := d.decryptAPIKey(ch)
	if err != nil {
		return err
	}
	url := ch.EndpointURL
	if url == "" {
		url = defaultOpsgenieURL
	}
	first := payloads[0]
	details := map[string]string{}
	for k, v := range incidentDetails(payloads)["changes_by_table"].(map[string]interface{}) {
		details[k] = fmt.Sprint(v)
	}
	body, err := json.Marshal(map[string]interface{}{
		"message":     truncate("FinDiff: "+batchTitle(payloads), 130),
		"alias":       truncate(dedupKey(payloads), 512),
		"description": truncate(formatBatch(payloads), 15000),
		"priority":    "P3",
		"source":      "FinDiff " + first.Environment,
		"tags":        []string{"findiff", first.Environment},
		"details":     details,
	})
	if err != nil {
		return fmt.Errorf("encoding opsgenie alert: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("the webhook address is not valid: %w", withoutURL(err))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "GenieKey "+key)
	return d.doAndCheck(req)
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
