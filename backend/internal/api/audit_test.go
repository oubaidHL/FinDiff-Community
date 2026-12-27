// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSensitiveKey(t *testing.T) {
	for _, k := range []string{"password", "temp_password", "current_password", "api_key", "apiKey", "smtp_password", "webhook_url", "connection_string", "Authorization", "client_secret", "access_token", "X-Custom-Auth", "api_key_encrypted", "code", "recovery_code", "challenge"} {
		if !sensitiveKey(k) {
			t.Errorf("%q should be treated as sensitive", k)
		}
	}
	for _, k := range []string{"name", "role", "username", "table_name", "description", "interval", "from", "to", "enabled"} {
		if sensitiveKey(k) {
			t.Errorf("%q should not be redacted", k)
		}
	}
}

func TestSanitizeAuditBodyRedactsNested(t *testing.T) {
	in := `{"username":"bob","temp_password":"hunter2hunter2","channels":[{"type":"slack","webhook_url":"https://hooks.slack.com/T/B/secret","name":"ops"}],"nested":{"api_key":"sk-123","keep":1}}`
	out := sanitizeAuditBody([]byte(in))
	for _, leaked := range []string{"hunter2", "hooks.slack.com", "sk-123"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("secret %q leaked into audit body: %s", leaked, out)
		}
	}
	var v map[string]interface{}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("sanitized body is not valid JSON: %v", err)
	}
	if v["username"] != "bob" {
		t.Errorf("non-sensitive field lost: %v", v)
	}
	if !strings.Contains(out, `"ops"`) || !strings.Contains(out, `"keep":1`) {
		t.Errorf("non-sensitive nested fields should survive: %s", out)
	}
}

func TestSanitizeAuditBodyNonJSON(t *testing.T) {
	if got := sanitizeAuditBody([]byte("not json {")); !strings.Contains(got, "not recorded") {
		t.Errorf("non-JSON body should be replaced by a marker, got %q", got)
	}
	if got := sanitizeAuditBody(nil); got != "" {
		t.Errorf("empty body should stay empty, got %q", got)
	}
}

func TestAuditSkipped(t *testing.T) {
	for _, r := range []string{"/api/auth/logout", "/api/ai/conversations/{id}/messages", "/api/ai/conversations"} {
		if !auditSkipped(r) {
			t.Errorf("%s should be skipped", r)
		}
	}
	for _, r := range []string{"/api/users", "/api/databases/{id}/groups", "/api/settings/ai", "/api/auth/change-password"} {
		if auditSkipped(r) {
			t.Errorf("%s must be audited", r)
		}
	}
}
