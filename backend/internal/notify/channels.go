// SPDX-License-Identifier: AGPL-3.0-only

package notify

// ChannelConfig is one configured alert destination. All channel configs
// live together as a JSON array under the "notification_channels" key in
// app_settings; secrets (SMTPPasswordEncrypted, APIKeyEncrypted) are
// encrypted the same way monitored database connection strings are
// (internal/crypto), never stored plain.
type ChannelConfig struct {
	ID      string `json:"id"`
	Type    string `json:"type"` // slack, teams, smtp, generic_http, pagerduty, opsgenie
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`

	// Delivery is "immediate" (default, also when empty) or "digest": digest
	// channels queue alerts and receive one summary when digests are flushed.
	Delivery string `json:"delivery,omitempty"`

	// slack, teams, generic_http
	WebhookURL string `json:"webhook_url,omitempty"`

	// generic_http only: optional extra headers (e.g. auth)
	Headers map[string]string `json:"headers,omitempty"`
	// generic_http only: when true, post one JSON document per batch
	// (event FINDIFF_CONFIG_CHANGED_BATCH) instead of one POST per event. Off
	// by default because the per-event payload is the documented contract
	// existing receivers rely on.
	Batch bool `json:"batch,omitempty"`

	// smtp
	SMTPHost              string   `json:"smtp_host,omitempty"`
	SMTPPort              int      `json:"smtp_port,omitempty"`
	SMTPUsername          string   `json:"smtp_username,omitempty"`
	SMTPPasswordEncrypted string   `json:"smtp_password_encrypted,omitempty"`
	SMTPFrom              string   `json:"smtp_from,omitempty"`
	SMTPTo                []string `json:"smtp_to,omitempty"`

	// pagerduty (Events API v2 routing key) and opsgenie (API key)
	APIKeyEncrypted string `json:"api_key_encrypted,omitempty"`
	// EndpointURL overrides the vendor API base, e.g. Opsgenie's EU region
	// (https://api.eu.opsgenie.com/v2/alerts). Empty uses the default.
	EndpointURL string `json:"endpoint_url,omitempty"`
}

const SettingsKeyChannels = "notification_channels"

const (
	DeliveryImmediate = "immediate"
	DeliveryDigest    = "digest"
)

func (c ChannelConfig) isDigest() bool { return c.Delivery == DeliveryDigest }

// isIncidentTool reports channels that page people (PagerDuty, Opsgenie).
func (c ChannelConfig) isIncidentTool() bool { return c.Type == "pagerduty" || c.Type == "opsgenie" }
