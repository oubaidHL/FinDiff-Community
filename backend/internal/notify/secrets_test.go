// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Send errors go to System Health, which every signed-in user can read; a
// webhook address is a credential and must not be in them.
func TestSendErrorsDoNotContainTheWebhookAddress(t *testing.T) {
	d, _, box := newTestDispatcher(t)
	key, err := box.Encrypt("key")
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"slack", "teams", "generic_http", "pagerduty", "opsgenie"} {
		for _, address := range []string{"http://127.0.0.1:1/services/HOOKSECRET", "http://127.0.0.1:1/%zz/HOOKSECRET"} {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := d.SendTest(ctx, ChannelConfig{Type: typ, WebhookURL: address, EndpointURL: address, APIKeyEncrypted: key}, Payload{})
			cancel()
			if err == nil || strings.Contains(err.Error(), "HOOKSECRET") || strings.Contains(err.Error(), "no API key") {
				t.Errorf("%s: %v", typ, err)
			}
		}
	}
}
