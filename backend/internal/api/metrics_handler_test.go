// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteLabeledSortedAndQuoted(t *testing.T) {
	var b strings.Builder
	writeLabeled(&b, "m", "gauge", "help", "k", map[string]float64{"b": 2, "a": 1})
	want := "# HELP m help\n# TYPE m gauge\nm{k=\"a\"} 1\nm{k=\"b\"} 2\n"
	if b.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestFillZero(t *testing.T) {
	m := map[string]float64{"INSERT": 3}
	fillZero(m, "INSERT", "UPDATE", "DELETE")
	if m["INSERT"] != 3 || m["UPDATE"] != 0 || m["DELETE"] != 0 || len(m) != 3 {
		t.Fatalf("unexpected: %v", m)
	}
}

func TestHTTPCounterClassifiesStatus(t *testing.T) {
	c := newHTTPCounter()
	h := c.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		_, _ = w.Write([]byte("ok")) // implicit 200
	}))
	for _, p := range []string{"/ok", "/ok", "/bad"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
	}
	got := c.snapshot()
	if got["2xx"] != 2 || got["4xx"] != 1 {
		t.Fatalf("counts = %v", got)
	}
}

func TestMetricsDisabledWithoutToken(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleMetrics(rec, httptest.NewRequest("GET", "/api/metrics", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404 when no token is configured", rec.Code)
	}
}

func TestPasswordChangeAllowlist(t *testing.T) {
	for _, p := range []string{"/api/auth/me", "/api/auth/logout", "/api/auth/change-password"} {
		if !passwordChangeAllowed[p] {
			t.Errorf("%s must stay reachable while a password change is pending", p)
		}
	}
	for _, p := range []string{"/api/databases", "/api/users", "/api/settings/ai", "/api/auth/login"} {
		if passwordChangeAllowed[p] {
			t.Errorf("%s must be blocked while a password change is pending", p)
		}
	}
}
