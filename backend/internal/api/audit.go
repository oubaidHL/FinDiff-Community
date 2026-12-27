// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/networkini/findiff/backend/internal/store"
)

const (
	// auditMaxBody bounds how much of a request body is captured. Larger JSON
	// bodies are recorded as a size marker rather than truncated, so a stored
	// body is always complete valid JSON.
	auditMaxBody = 32 * 1024
	redacted     = "[REDACTED]"
)

// sensitiveKey reports whether a JSON field name looks like it carries a
// secret. Matching is by substring on the lowercased name, so new fields like
// "api_key", "smtp_password" or "webhook_url" are caught without a list update.
// URLs are included on purpose: Slack/Teams webhook URLs are bearer secrets.
func sensitiveKey(k string) bool {
	k = strings.ToLower(k)
	for _, frag := range []string{"password", "passwd", "secret", "token", "key", "credential", "connection", "auth", "url", "dsn", "code", "otp", "recovery", "challenge"} {
		if strings.Contains(k, frag) {
			return true
		}
	}
	return false
}

// redactJSON walks decoded JSON and replaces the value of every sensitive key.
func redactJSON(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, val := range t {
			if sensitiveKey(k) {
				t[k] = redacted
			} else {
				t[k] = redactJSON(val)
			}
		}
		return t
	case []interface{}:
		for i, val := range t {
			t[i] = redactJSON(val)
		}
		return t
	default:
		return v
	}
}

// sanitizeAuditBody returns a redacted JSON string for storage, or a short
// marker when the body can't be safely captured.
func sanitizeAuditBody(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return `"[non-JSON body not recorded]"`
	}
	out, err := json.Marshal(redactJSON(v))
	if err != nil {
		return `"[body not recorded]"`
	}
	return string(out)
}

// auditSkipped are mutating routes that are deliberately not audited: they
// are high-volume or carry user conversation content rather than
// configuration, and logout changes no shared state.
func auditSkipped(route string) bool {
	return route == "/api/auth/logout" || strings.HasPrefix(route, "/api/ai/conversations")
}

// archivePath is audited although it only reads: an archive holds real values of the databases.
const archivePath = "/api/settings/retention/archives/"

// auditMiddleware records every mutating API call (POST/PUT/PATCH/DELETE) and
// every download of an archive after it completes, including denied and failed attempts. Mount it inside
// the authenticated group, after loadUser, and outside the role groups so it
// sees their 403s. Recording happens in the same request but never changes the
// response; a failed insert is logged to System Health and swallowed.
func (s *Server) auditMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			if !strings.HasPrefix(r.URL.Path, archivePath) {
				next.ServeHTTP(w, r)
				return
			}
		}

		// Capture small JSON bodies only; restore the body so the handler still
		// reads it in full. Multipart/large uploads are never buffered.
		var captured string
		isJSON := strings.HasPrefix(r.Header.Get("Content-Type"), "application/json")
		if isJSON && r.ContentLength > 0 && r.ContentLength <= auditMaxBody && r.Body != nil {
			raw, err := io.ReadAll(io.LimitReader(r.Body, auditMaxBody+1))
			if err == nil {
				r.Body = io.NopCloser(bytes.NewReader(raw))
				captured = sanitizeAuditBody(raw)
			}
		} else if isJSON && r.ContentLength > auditMaxBody {
			captured = `"[body too large to record]"`
		}

		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)

		rctx := chi.RouteContext(r.Context())
		route := r.URL.Path
		params := map[string]string{}
		if rctx != nil {
			if p := rctx.RoutePattern(); p != "" {
				route = p
			}
			for i, k := range rctx.URLParams.Keys {
				if k != "*" && i < len(rctx.URLParams.Values) {
					params[k] = rctx.URLParams.Values[i]
				}
			}
		}
		if auditSkipped(route) {
			return
		}
		user, ok := r.Context().Value(currentUserKey{}).(*store.User)
		if !ok {
			return
		}
		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		paramsJSON, _ := json.Marshal(params)

		// Detached context: the client may have disconnected, but the record of
		// what already happened must still be written.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if err := s.store.InsertAuditEntry(ctx, store.AuditEntry{
			ActorID: user.ID, ActorName: user.Username,
			Method: r.Method, Route: route,
			Params: string(paramsJSON), Body: captured, Status: status,
		}); err != nil {
			s.telemetry.Emit(ctx, "AUDIT_WRITE_FAILED", "api", "ERROR", nil, "could not write audit entry: "+err.Error(), nil)
		}
	})
}

type auditPage struct {
	Entries []store.AuditEntry `json:"entries"`
	Total   int64              `json:"total"`
}

func (s *Server) handleListAuditLog(w http.ResponseWriter, r *http.Request) {
	limit, offset := parseLimitOffset(r, 50)
	from, to := parseTimeRange(r)
	filter := store.AuditFilter{
		Actor:   r.URL.Query().Get("actor"),
		Method:  r.URL.Query().Get("method"),
		Route:   r.URL.Query().Get("route"),
		Outcome: r.URL.Query().Get("outcome"),
		From:    from, To: to,
		Limit: limit, Offset: offset,
	}
	entries, err := s.store.ListAuditEntries(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	total, err := s.store.CountAuditEntries(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, auditPage{Entries: entries, Total: total})
}
