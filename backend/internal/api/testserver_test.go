// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/api/ws"
	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/diffengine"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/quality"
	"github.com/networkini/findiff/backend/internal/scheduler"
	"github.com/networkini/findiff/backend/internal/statswatch"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

const testPassword = "invented-pass-1"

// testApp is the real router on a throwaway store.
type testApp struct {
	t     *testing.T
	store *store.Store
	srv   *Server
	url   string
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	t.Setenv("FINDIFF_PUBLIC_URL", "")
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := crypto.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	rec := telemetry.New(st)
	dispatcher, hub, aiSvc := notify.NewDispatcher(st, box, rec), ws.NewHub(), ai.NewService(st, box, dir)
	snapshots := diffengine.NewService(st, box, rec, dispatcher, hub)
	srv := NewServer(st, box, auth.New(st), rec, snapshots, scheduler.New(st, snapshots, rec, aiSvc), dispatcher, aiSvc, hub)
	srv.SetQualityService(quality.New(st, box))
	srv.SetStatisticsService(statswatch.New(st, box, rec, dispatcher))
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)
	return &testApp{t: t, store: st, srv: srv, url: ts.URL}
}

func (a *testApp) addUser(name, role string) (id string) {
	a.t.Helper()
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		a.t.Fatal(err)
	}
	if id, err = a.store.CreateUser(context.Background(), name, hash); err != nil {
		a.t.Fatal(err)
	}
	if err := a.store.UpdateUserRole(context.Background(), id, role); err != nil {
		a.t.Fatal(err)
	}
	return id
}

type reply struct {
	status int
	body   string
	header http.Header
}

func (a *testApp) call(cookie, method, path, body string, headers ...string) reply {
	a.t.Helper()
	req, err := http.NewRequest(method, a.url+path, strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	if cookie != "" {
		req.Header.Set("Cookie", auth.SessionCookieName+"="+cookie)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return reply{res.StatusCode, string(b), res.Header}
}

func (a *testApp) login(name, password string, headers ...string) (string, reply) {
	a.t.Helper()
	b, _ := json.Marshal(map[string]string{"username": name, "password": password})
	r := a.call("", "POST", "/api/auth/login", string(b), headers...)
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == auth.SessionCookieName {
			return c.Value, r
		}
	}
	return "", r
}

func (a *testApp) signIn(name string) string {
	a.t.Helper()
	c, r := a.login(name, testPassword)
	if c == "" {
		a.t.Fatalf("sign-in of %s failed: %d %s", name, r.status, r.body)
	}
	return c
}
