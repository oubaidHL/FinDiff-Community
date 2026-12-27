// SPDX-License-Identifier: AGPL-3.0-only

package updatecheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.2.0", "1.1.9", 1}, {"1.10.0", "1.9.0", 1}, {"2.0.0", "1.99.99", 1}, {"1.1.0", "1.1.0", 0},
		{"v1.1.1", "1.1.0", 1}, {"1.1", "1.1.0", 0}, {"1.0.9", "1.1.0", -1},
		{"1.2.0-rc1", "1.1.0", 1}, {"1.2.0", "dev", 0}, {"junk", "1.0.0", 0},
	} {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func serve(t *testing.T, status int, body string, ua *string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ua != nil {
			*ua = r.Header.Get("User-Agent")
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func TestUpdateAvailableAndNothingElseIsSent(t *testing.T) {
	var ua string
	c := New("1.1.0", serve(t, 200, `{"version":"1.2.0","released":"2026-11-01","notes":"Faster dumps","url":"https://findiff.fr/#whatsnew"}`, &ua), true)
	st := c.CheckNow(context.Background())
	if !st.UpdateAvailable || st.Latest != "1.2.0" || st.Notes != "Faster dumps" || st.CheckedAt == nil {
		t.Fatalf("%+v", st)
	}
	if ua != "FinDiff/1.1.0" {
		t.Fatalf("user agent %q: only the version may be disclosed", ua)
	}
}

func TestUpToDateDevBuildAndUnsafeLinks(t *testing.T) {
	if st := New("1.2.0", serve(t, 200, `{"version":"1.2.0"}`, nil), true).CheckNow(context.Background()); st.UpdateAvailable {
		t.Fatal("same version flagged")
	}
	if st := New("dev", serve(t, 200, `{"version":"9.9.9"}`, nil), true).CheckNow(context.Background()); st.UpdateAvailable {
		t.Fatal("a dev build must not be told to update")
	}
	st := New("1.0.0", serve(t, 200, `{"version":"1.1.0","url":"javascript:alert(1)"}`, nil), true).CheckNow(context.Background())
	if !st.UpdateAvailable || st.URL != "" {
		t.Fatalf("unsafe link kept: %+v", st)
	}
}

func TestFailureKeepsTheLastAnswer(t *testing.T) {
	okURL := serve(t, 200, `{"version":"1.2.0"}`, nil)
	c := New("1.1.0", okURL, true)
	c.CheckNow(context.Background())
	c.url = serve(t, 500, `boom`, nil)
	st := c.CheckNow(context.Background())
	if !st.UpdateAvailable || st.Error == "" {
		t.Fatalf("an offline check must keep the known update and report the error: %+v", st)
	}
	c.url = serve(t, 200, `not json`, nil)
	if st := c.CheckNow(context.Background()); !strings.Contains(st.Error, "not valid JSON") {
		t.Fatalf("%+v", st)
	}
	c.url = serve(t, 200, `{"version":"soon"}`, nil)
	if st := c.CheckNow(context.Background()); st.Error == "" || st.Latest != "1.2.0" {
		t.Fatalf("%+v", st)
	}
}

func TestDisabledNeverCallsOut(t *testing.T) {
	called := false
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer s.Close()
	c := New("1.0.0", s.URL, false)
	st := c.CheckNow(context.Background())
	if called || st.Enabled || st.UpdateAvailable {
		t.Fatalf("called=%v %+v", called, st)
	}
}
