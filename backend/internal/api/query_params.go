// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"
	"strconv"
	"time"
)

// parseLimitOffset reads the two pagination query params every list
// endpoint shares, applying defaultLimit when limit is absent so each
// handler doesn't have to repeat the same fallback logic.
func parseLimitOffset(r *http.Request, defaultLimit int) (limit, offset int) {
	limit = defaultLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	return limit, offset
}

// parseTimeRange reads "from"/"to" query params as RFC3339 timestamps
// (what a JS `Date.toISOString()` produces) — nil when absent or
// unparseable, so an invalid value degrades to "no filter" rather than a
// 400 for what's a convenience filter, not a required parameter.
func parseTimeRange(r *http.Request) (from, to *time.Time) {
	if v := r.URL.Query().Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			from = &t
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			to = &t
		}
	}
	return from, to
}
