// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// sendGenericHTTP POSTs the canonical payload exactly as-is (the shape
// documented in the spec), one request per event, so any existing receiver
// keeps working. With ch.Batch set it instead posts one document per batch.
func (d *Dispatcher) sendGenericHTTP(ctx context.Context, ch ChannelConfig, payloads []Payload) error {
	if ch.Batch {
		return d.postGenericJSON(ctx, ch, batchEnvelope{
			Event:       "FINDIFF_CONFIG_CHANGED_BATCH",
			Environment: payloads[0].Environment,
			Count:       len(payloads),
			Events:      payloads,
		})
	}
	var firstErr error
	for _, p := range payloads {
		if err := d.postGenericJSON(ctx, ch, p); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

type batchEnvelope struct {
	Event       string    `json:"event"`
	Environment string    `json:"environment"`
	Count       int       `json:"count"`
	Events      []Payload `json:"events"`
}

func (d *Dispatcher) postGenericJSON(ctx context.Context, ch ChannelConfig, v interface{}) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encoding payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("the webhook address is not valid: %w", withoutURL(err))
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range ch.Headers {
		req.Header.Set(k, v)
	}

	return d.doAndCheck(req)
}

// withoutURL drops the address from an HTTP client error and keeps the cause. A
// Slack or Teams webhook address is itself the secret, and these errors are
// recorded in System Health, which every signed-in user can read.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (d *Dispatcher) doAndCheck(req *http.Request) error {
	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("sending request to %s: %w", req.URL.Host, withoutURL(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook endpoint returned status %d", resp.StatusCode)
	}
	return nil
}
