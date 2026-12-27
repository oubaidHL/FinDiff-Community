// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/notify"
)

func TestSecurityHeaders(t *testing.T) {
	a := newTestApp(t)
	for _, path := range []string{"/", "/shared/abc", "/api/livez"} {
		h := a.call("", "GET", path, "").header
		if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self';") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: policy %q", path, csp)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "same-origin" {
			t.Errorf("%s: headers %v", path, h)
		}
	}
	if cc := a.call("", "GET", "/api/livez", "").header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("API answers may be cached: %q", cc)
	}
}

func TestChangesFromOtherSitesAreRefused(t *testing.T) {
	a := newTestApp(t)
	a.addUser("ada", auth.RoleAdmin)
	ada := a.signIn("ada")
	body := `{"username":"evil","temp_password":"` + testPassword + `","role":"admin"}`
	for _, from := range []string{"cross-site", "same-site"} {
		if r := a.call(ada, "POST", "/api/users", body, "Sec-Fetch-Site", from); r.status != 403 {
			t.Errorf("%s: %d %s", from, r.status, r.body)
		}
	}
	if u, _ := a.store.GetUserByUsername(context.Background(), "evil"); u != nil {
		t.Fatal("another site created an account")
	}
	// Links from elsewhere, the app itself, and tools without the header keep working.
	if r := a.call(ada, "GET", "/api/users", "", "Sec-Fetch-Site", "cross-site"); r.status != 200 {
		t.Errorf("GET: %d", r.status)
	}
	for i, h := range [][]string{{"Sec-Fetch-Site", "same-origin"}, nil} {
		b := strings.Replace(body, "evil", "ok"+string(rune('a'+i)), 1)
		if r := a.call(ada, "POST", "/api/users", b, h...); r.status != 200 {
			t.Errorf("%v: %d %s", h, r.status, r.body)
		}
	}
}

// Browsers leave Sec-Fetch-Site out over plain HTTP, except for localhost; Origin is always sent.
func TestOtherAppsOnTheSameHostAreRefusedOverHTTP(t *testing.T) {
	a := newTestApp(t)
	a.addUser("ada", auth.RoleAdmin)
	ada := a.signIn("ada")
	for i, c := range []struct {
		host, origin, public string
		headers              []string
		want                 int
	}{
		{host: "findiff.test:8080", origin: "http://findiff.test:8080", want: 200},
		{host: "FinDiff.test:8080", origin: "http://findiff.test:8080", want: 200},
		{host: "findiff.test", origin: "http://findiff.test", want: 200},
		{host: "findiff.test", origin: "https://findiff.test", headers: []string{"X-Forwarded-Proto", "https"}, want: 200},
		{host: "[::1]:8080", origin: "http://[::1]:8080", want: 200},
		{host: "app:8080", origin: "http://findiff.test", public: "http://findiff.test/", want: 200},
		{host: "app:8080", origin: "https://findiff.test", public: "https://findiff.test", want: 200},
		{host: "app:8080", origin: "http://findiff.test:81", public: "http://findiff.test", want: 403},
		{host: "findiff.test:8080", origin: "http://findiff.test:9090", want: 403},
		{host: "findiff.test:8080", origin: "http://findiff.test", want: 403},
		{host: "findiff.test", origin: "https://findiff.test", want: 403}, // another app on port 443
		{host: "findiff.test:8080", origin: "http://wiki.findiff.test:8080", want: 403},
		{host: "findiff.test:8080", origin: "null", want: 403},
	} {
		t.Setenv("FINDIFF_PUBLIC_URL", c.public)
		name := "user" + string(rune('a'+i))
		body := `{"username":"` + name + `","temp_password":"` + testPassword + `","role":"admin"}`
		r := a.call(ada, "POST", "/api/users", body, append([]string{"Host", c.host, "Origin", c.origin, "Content-Type", "text/plain"}, c.headers...)...)
		u, _ := a.store.GetUserByUsername(context.Background(), name)
		if r.status != c.want || (u != nil) != (c.want == 200) {
			t.Errorf("page %s, request to %s, public address %q: %d %s", c.origin, c.host, c.public, r.status, r.body)
		}
	}
}

func TestLargeRequestsAreRefused(t *testing.T) {
	a := newTestApp(t)
	a.addUser("ada", auth.RoleAdmin)
	// Before sign-in: 64 KB. A name no account can have is refused and not stored in the event log.
	if r := a.call("", "POST", "/api/auth/login", `{"username":"`+strings.Repeat("a", maxPublicBody)+`"}`); r.status != 400 {
		t.Errorf("large sign-in: %d", r.status)
	}
	if _, r := a.login(strings.Repeat("a", maxUsername+1), "x"); r.status != 401 {
		t.Errorf("long name: %d", r.status)
	}
	events, err := a.store.ListRecentAppEvents(context.Background(), 50)
	if err != nil || len(events) != 0 {
		t.Errorf("%d events stored (%v), want none", len(events), err)
	}
	if r := a.call(a.signIn("ada"), "POST", "/api/users", `{"username":"`+strings.Repeat("a", maxJSONBody)+`"}`); r.status != 400 {
		t.Errorf("large request: %d", r.status)
	}
}

func TestSessionCookieIsSecureOverHTTPS(t *testing.T) {
	a := newTestApp(t)
	a.addUser("ada", auth.RoleAdmin)
	t.Setenv("FINDIFF_PUBLIC_URL", "https://findiff.example")
	for _, c := range []struct {
		name    string
		headers []string
		secure  bool
	}{
		{"public address", []string{"Host", "findiff.example"}, true},
		{"proxy says https", []string{"X-Forwarded-Proto", "https"}, true},
		{"opened directly over http", nil, false}, // a Secure cookie would be dropped: no sign-in possible
	} {
		_, r := a.login("ada", testPassword, c.headers...)
		cookie := r.header.Get("Set-Cookie")
		if strings.Contains(cookie, "; Secure") != c.secure || !strings.Contains(cookie, "HttpOnly") {
			t.Errorf("%s: %q", c.name, cookie)
		}
		// A browser ignores a removal over HTTPS that would replace a Secure cookie by one without.
		cookie = a.call(a.signIn("ada"), "POST", "/api/auth/logout", "", c.headers...).header.Get("Set-Cookie")
		if strings.Contains(cookie, "; Secure") != c.secure || !strings.Contains(cookie, "Max-Age=0") {
			t.Errorf("%s, sign-out: %q", c.name, cookie)
		}
	}
}

// Every place that checks a password or a code must let guesses take turns, or requests
// sent at the same moment all pass before the first failure is counted.
func TestParallelGuessesHitTheLockout(t *testing.T) {
	for name, prepare := range map[string]func(a *testApp, session string) (path, body string){
		"sign-in": func(*testApp, string) (string, string) {
			return "/api/auth/login", `{"username":"ada","password":"wrong"}`
		},
		"change password": func(*testApp, string) (string, string) {
			return "/api/auth/change-password", `{"current_password":"wrong","new_password":"invented-pass-2"}`
		},
		"second factor at sign-in": func(a *testApp, session string) (string, string) {
			a.enable2FA(session)
			_, r := a.login("ada", testPassword)
			var c struct{ Challenge string }
			json.Unmarshal([]byte(r.body), &c)
			return "/api/auth/login/2fa", `{"challenge":"` + c.Challenge + `","recovery_code":"aaaa-aaaa"}`
		},
		"second factor on": func(a *testApp, session string) (string, string) {
			a.call(session, "POST", "/api/auth/2fa/setup", "")
			return "/api/auth/2fa/enable", `{"code":"000000"}`
		},
		"second factor off": func(a *testApp, session string) (string, string) {
			a.enable2FA(session)
			return "/api/auth/2fa/disable", `{"password":"wrong","code":"000000"}`
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newTestApp(t)
			a.addUser("ada", auth.RoleAdmin)
			session := a.signIn("ada")
			path, body := prepare(a, session)
			var wg sync.WaitGroup
			var mu sync.Mutex
			checked, start := 0, make(chan struct{})

			// The first guess waits for one that is still being checked.
			release, first := a.srv.limiter.Hold("ada", "127.0.0.1"), make(chan reply, 1)
			go func() { first <- a.call(session, "POST", path, body) }()
			select {
			case r := <-first:
				t.Errorf("did not wait: %d %s", r.status, r.body)
				release()
			case <-time.After(200 * time.Millisecond):
				release()
				<-first
			}
			checked++

			for i := 0; i < 30; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					r := a.call(session, "POST", path, body)
					mu.Lock()
					defer mu.Unlock()
					if r.status == 200 {
						t.Errorf("accepted: %s", r.body)
					}
					if r.status != 429 && !strings.Contains(r.body, "expired") {
						checked++
					}
				}()
			}
			close(start)
			wg.Wait()
			if checked != 5 {
				t.Errorf("%d guesses checked, want 5", checked)
			}
		})
	}
}

func (a *testApp) enable2FA(session string) {
	a.t.Helper()
	var s struct{ Secret string }
	json.Unmarshal([]byte(a.call(session, "POST", "/api/auth/2fa/setup", "").body), &s)
	r := a.call(session, "POST", "/api/auth/2fa/enable", `{"code":"`+totpNow(a.t, s.Secret)+`"}`)
	if r.status != 200 {
		a.t.Fatalf("two-factor setup: %d %s", r.status, r.body)
	}
}

// totpNow is what an authenticator app shows for the secret (RFC 6238).
func totpNow(t *testing.T, secret string) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	h := hmac.New(sha1.New, key)
	binary.Write(h, binary.BigEndian, time.Now().Unix()/30)
	sum := h.Sum(nil)
	n := binary.BigEndian.Uint32(sum[sum[19]&15:]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1000000)
}

func TestChangingThePasswordSignsOutOtherSessions(t *testing.T) {
	a := newTestApp(t)
	a.addUser("vera", auth.RoleViewer)
	a.addUser("victor", auth.RoleViewer)
	mine, other, victor := a.signIn("vera"), a.signIn("vera"), a.signIn("victor")

	if r := a.call(mine, "POST", "/api/auth/change-password", `{"current_password":"wrong","new_password":"invented-pass-2"}`); r.status != 400 {
		t.Fatalf("wrong password: %d", r.status)
	}
	if r := a.call(other, "GET", "/api/auth/me", ""); r.status != 200 {
		t.Fatal("a failed change must not sign anyone out")
	}
	if r := a.call(mine, "POST", "/api/auth/change-password", `{"current_password":"`+testPassword+`","new_password":"invented-pass-2"}`); r.status != 200 {
		t.Fatalf("change: %d %s", r.status, r.body)
	}
	for name, c := range map[string]struct {
		cookie string
		want   int
	}{"this session": {mine, 200}, "the other session": {other, 401}, "another user": {victor, 200}} {
		if r := a.call(c.cookie, "GET", "/api/auth/me", ""); r.status != c.want {
			t.Errorf("%s: %d, want %d", name, r.status, c.want)
		}
	}
	// Guessing the current password from a stolen session is limited too.
	for i := 0; i < 5; i++ {
		a.call(mine, "POST", "/api/auth/change-password", `{"current_password":"wrong","new_password":"invented-pass-3"}`)
	}
	if r := a.call(mine, "POST", "/api/auth/change-password", `{"current_password":"wrong","new_password":"invented-pass-3"}`); r.status != 429 {
		t.Errorf("sixth guess: %d, want 429", r.status)
	}
}

func TestLoggedAddressHidesCredentials(t *testing.T) {
	for in, want := range map[string]string{
		"/shared/TOKEN":                          "/shared/[hidden]",
		"/api/shared/TOKEN":                      "/api/shared/[hidden]",
		"/api/shared/TOKEN/file?ticket=T":        "/api/shared/[hidden]/file?[hidden]",
		"/api/auth/oidc/callback?code=C&state=S": "/api/auth/oidc/callback?[hidden]",
		"/api/databases/1/diff-events?limit=5":   "/api/databases/1/diff-events?limit=5",
		"/api/share-requests/1":                  "/api/share-requests/1",
	} {
		if got := loggedURI(in); got != want {
			t.Errorf("%s logged as %s, want %s", in, got, want)
		}
	}
}

func TestRequestLogHidesCredentials(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w // the logger takes it when the router is built
	a := newTestApp(t)
	os.Stdout = stdout
	a.call("", "GET", "/api/shared/SHARETOKEN/file?ticket=TICKET", "")
	a.call("", "GET", "/api/auth/oidc/callback?code=SSOCODE&state=x", "")
	a.call("", "GET", "/api/livez", "")
	w.Close()
	log, _ := io.ReadAll(r)
	if !strings.Contains(string(log), "/api/livez") || !strings.Contains(string(log), "/api/shared/[hidden]") {
		t.Errorf("requests missing in the log: %s", log)
	}
	for _, secret := range []string{"SHARETOKEN", "TICKET", "SSOCODE"} {
		if strings.Contains(string(log), secret) {
			t.Errorf("%s is in the log: %s", secret, log)
		}
	}
}

func TestStoredChannelSecretsStayWithTheirServer(t *testing.T) {
	a := newTestApp(t)
	a.addUser("ada", auth.RoleAdmin)
	ada := a.signIn("ada")
	save := func(ch string) reply { return a.call(ada, "PUT", "/api/settings/webhooks", "["+ch+"]") }
	stored := func() notify.ChannelConfig {
		l, err := a.srv.notify.LoadChannels(context.Background())
		if err != nil || len(l) != 1 {
			t.Fatalf("%v %v", l, err)
		}
		return l[0]
	}

	if r := save(`{"id":"m","type":"smtp","name":"mail","smtp_host":"mail.example","smtp_password_encrypted":"pw"}`); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if r := save(`{"id":"m","type":"smtp","name":"renamed","smtp_host":"mail.example"}`); r.status != 200 || stored().SMTPPasswordEncrypted == "" {
		t.Errorf("an ordinary edit lost the password: %d %s", r.status, r.body)
	}
	moved := `{"id":"m","type":"smtp","name":"mail","smtp_host":"other.example"}`
	if r := save(moved); r.status != 400 {
		t.Errorf("save with a new server: %d", r.status)
	}
	if r := a.call(ada, "POST", "/api/settings/webhooks/test", moved); r.status != 400 {
		t.Errorf("test with a new server: %d %s", r.status, r.body)
	}
	if stored().SMTPHost != "mail.example" {
		t.Error("the refused change was stored")
	}
	if r := save(`{"id":"m","type":"smtp","name":"mail","smtp_host":"mail.example","smtp_port":2525}`); r.status != 400 {
		t.Errorf("another port of the server: %d", r.status)
	}
	if r := save(`{"id":"m","type":"slack","name":"mail","webhook_url":"https://chat.example/x"}`); r.status != 200 {
		t.Errorf("turning it into another kind of channel: %d %s", r.status, r.body)
	}
}

func TestStoredAlertKeysStayWithTheirService(t *testing.T) {
	a := newTestApp(t)
	a.addUser("ada", auth.RoleAdmin)
	ada := a.signIn("ada")
	save := func(ch string) reply { return a.call(ada, "PUT", "/api/settings/webhooks", "["+ch+"]") }
	for _, typ := range []string{"pagerduty", "opsgenie"} {
		other := map[string]string{"pagerduty": "opsgenie", "opsgenie": "pagerduty"}[typ]
		if r := save(`{"id":"k","type":"` + typ + `","name":"n","api_key_encrypted":"key"}`); r.status != 200 {
			t.Fatalf("%d %s", r.status, r.body)
		}
		if r := save(`{"id":"k","type":"` + typ + `","name":"renamed"}`); r.status != 200 {
			t.Errorf("%s: an ordinary edit: %d %s", typ, r.status, r.body)
		}
		if l, _ := a.srv.notify.LoadChannels(context.Background()); len(l) != 1 || l[0].APIKeyEncrypted == "" {
			t.Errorf("%s: an ordinary edit lost the key", typ)
		}
		if r := save(`{"id":"k","type":"` + typ + `","name":"n","endpoint_url":"https://other.example"}`); r.status != 400 {
			t.Errorf("%s: another address: %d", typ, r.status)
		}
		if r := save(`{"id":"k","type":"` + other + `","name":"n"}`); r.status != 400 {
			t.Errorf("%s to %s: %d", typ, other, r.status)
		}
	}
}

func TestStoredAIKeyStaysWithItsProvider(t *testing.T) {
	a := newTestApp(t)
	a.addUser("ada", auth.RoleAdmin)
	ada := a.signIn("ada")
	for _, c := range []struct {
		name, settings string
		status         int
		hasKey         bool
	}{
		{"first key", `{"provider":"openai","model":"a","api_key":"k"}`, 200, true},
		{"another model", `{"provider":"openai","model":"b"}`, 200, true},
		{"another address", `{"provider":"openai","model":"b","base_url":"https://other.example/v1"}`, 400, true},
		{"another provider", `{"provider":"anthropic","model":"b"}`, 400, true},
		{"its own key", `{"provider":"anthropic","model":"b","api_key":"k2"}`, 200, true},
		{"a local server needs none", `{"provider":"ollama","model":"c"}`, 200, false},
		{"the old key is gone", `{"provider":"anthropic","model":"b"}`, 200, false},
	} {
		if r := a.call(ada, "PUT", "/api/settings/ai", c.settings); r.status != c.status {
			t.Errorf("%s: %d %s", c.name, r.status, r.body)
		}
		if r := a.call(ada, "GET", "/api/settings/ai", ""); strings.Contains(r.body, `"has_key":true`) != c.hasKey {
			t.Errorf("%s: %s", c.name, r.body)
		}
	}
}

// The answer to a wrong name and to a wrong password must be the same.
func TestUnknownNamesLookLikeWrongPasswords(t *testing.T) {
	a := newTestApp(t)
	a.addUser("ada", auth.RoleAdmin)
	_, known := a.login("ada", "wrong")
	_, unknown := a.login("nobody", "wrong")
	if known.status != unknown.status || known.body != unknown.body {
		b, _ := json.Marshal([]string{known.body, unknown.body})
		t.Errorf("%d and %d: %s", known.status, unknown.status, b)
	}
	// Nor may the time tell them apart: checking a password takes tens of milliseconds.
	fastest := func(name string) time.Duration {
		best := time.Hour
		for i := 0; i < 3; i++ {
			start := time.Now()
			if _, err := a.srv.auth.CheckPassword(context.Background(), name, "wrong"); err == nil {
				t.Fatal("wrong password accepted")
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	if k, u := fastest("ada"), fastest("nobody"); u < k/2 {
		t.Errorf("a known name takes %v, an unknown one %v", k, u)
	}
}
