// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type slackMessage struct {
	Text string `json:"text"`
}

func (d *Dispatcher) sendSlack(ctx context.Context, ch ChannelConfig, payloads []Payload) error {
	msg := slackMessage{Text: formatBatch(payloads)}
	body, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("encoding slack message: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("the webhook address is not valid: %w", withoutURL(err))
	}
	req.Header.Set("Content-Type", "application/json")

	return d.doAndCheck(req)
}

// formatSummary renders one payload as a plain-text message shared by
// Slack and Teams — both just want a readable summary, not the full JSON.
func formatSummary(payload Payload) string {
	if payload.Event == EventDailySummary {
		return formatDailySummary(payload)
	}
	if payload.Event == EventNotice {
		return formatNotice(payload)
	}
	if payload.Event == EventStatistics {
		return formatStatistics(payload)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "*%s* — %s (%s)\n", payload.TableLabel, payload.ChangeType, payload.Environment)
	if payload.Category != "" {
		fmt.Fprintf(&b, "Category: %s\n", payload.Category)
	}
	fmt.Fprintf(&b, "Table: `%s`\n", payload.TableRaw)
	for _, c := range payload.Changes {
		switch {
		case c.OldValue != "" && c.NewValue != "":
			fmt.Fprintf(&b, "• %s: `%s` → `%s`\n", c.ColumnLabel, c.OldValue, c.NewValue)
		case c.NewValue != "":
			fmt.Fprintf(&b, "• %s: `%s`\n", c.ColumnLabel, c.NewValue)
		default:
			fmt.Fprintf(&b, "• %s: (removed, was `%s`)\n", c.ColumnLabel, c.OldValue)
		}
	}
	return b.String()
}

// EventDailySummary marks the AI-written daily digest (see internal/dailysummary).
// Its text is prose, so channels show it as written instead of as a list of
// column changes.
const EventDailySummary = "FINDIFF_DAILY_SUMMARY"

func formatDailySummary(p Payload) string {
	text := ""
	if len(p.Changes) > 0 {
		text = p.Changes[0].NewValue
	}
	return fmt.Sprintf("*Daily summary — %s*\n%s\n", p.TableLabel, text)
}
