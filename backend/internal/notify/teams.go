// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// teamsCard is a minimal Office 365 Connector "MessageCard" — the format
// Teams incoming webhooks expect. Only the fields FinDiff needs are here.
type teamsCard struct {
	Type       string `json:"@type"`
	Context    string `json:"@context"`
	Summary    string `json:"summary"`
	ThemeColor string `json:"themeColor"`
	Title      string `json:"title"`
	Text       string `json:"text"`
}

func (d *Dispatcher) sendTeams(ctx context.Context, ch ChannelConfig, payloads []Payload) error {
	payload := payloads[0]
	card := teamsCard{
		Type:       "MessageCard",
		Context:    "http://schema.org/extensions",
		Summary:    "FinDiff: " + batchTitle(payloads) + " (" + payload.Environment + ")",
		ThemeColor: themeColorFor(payload.ChangeType),
		Title:      batchTitle(payloads),
		Text:       formatBatch(payloads),
	}

	body, err := json.Marshal(card)
	if err != nil {
		return fmt.Errorf("encoding teams card: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("the webhook address is not valid: %w", withoutURL(err))
	}
	req.Header.Set("Content-Type", "application/json")

	return d.doAndCheck(req)
}

func themeColorFor(changeType string) string {
	switch changeType {
	case "INSERT":
		return "2EB67D" // green
	case "DELETE":
		return "E01E5A" // red
	default:
		return "ECB22E" // amber
	}
}
