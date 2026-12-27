// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/diffengine"
	"github.com/networkini/findiff/backend/internal/dumps"
	"github.com/networkini/findiff/backend/internal/retention"
	"github.com/networkini/findiff/backend/internal/scheduler"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// apiFixture is the whole API over a real store and a real SQLite source, with one user per role.
type apiFixture struct {
	t       *testing.T
	ctx     context.Context
	st      *store.Store
	h       http.Handler
	dir     string
	db      string
	mapping string
	src     *sql.DB
	tokens  map[string]string
}

func newAPI(t *testing.T) *apiFixture {
	t.Helper()
	f := &apiFixture{t: t, ctx: context.Background(), dir: t.TempDir(), tokens: map[string]string{}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var err error
	f.st, err = store.Open(f.dir)
	must(err)
	t.Cleanup(func() { f.st.Close() })
	box, err := crypto.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	must(err)
	path := filepath.Join(t.TempDir(), "source.db")
	f.src, err = sql.Open("sqlite", path)
	must(err)
	t.Cleanup(func() { f.src.Close() })
	_, err = f.src.Exec(`CREATE TABLE rates (id INTEGER PRIMARY KEY, rate REAL, updated_at DATETIME); INSERT INTO rates VALUES (1, 1.5, '2026-01-01 10:00:00')`)
	must(err)
	enc, err := box.Encrypt(path)
	must(err)
	f.db, err = f.st.CreateMonitoredDatabase(f.ctx, store.MonitoredDatabase{Name: "prod", EngineType: "sqlite", ConnectionStringEncrypted: enc, SnapshotIntervalSeconds: 900, IsActive: true})
	must(err)
	f.mapping, err = f.st.UpsertTableMapping(f.ctx, store.TableMapping{DatabaseID: f.db, RawTableName: "rates", IsMonitored: true})
	must(err)

	authSvc, rec := auth.New(f.st), telemetry.New(f.st)
	for _, role := range []string{auth.RoleViewer, auth.RoleEditor, auth.RoleAdmin} {
		id, err := f.st.CreateUser(f.ctx, role, "x")
		must(err)
		must(f.st.UpdateUserRole(f.ctx, id, role))
		f.tokens[role], err = authSvc.StartSession(&store.User{ID: id, Username: role})
		must(err)
	}
	svc := diffengine.NewService(f.st, box, rec, nil, nil)
	srv := NewServer(f.st, box, authSvc, rec, svc, scheduler.New(f.st, svc, rec, nil), nil, nil, nil)
	d, err := dumps.New(f.st, box, filepath.Join(f.dir, "dumps"))
	must(err)
	srv.SetDumpService(d)
	f.h = srv.Router()
	return f
}

func (f *apiFixture) call(ctx context.Context, role, method, path, body string) (int, string) {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	if role != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: f.tokens[role]})
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	b, _ := io.ReadAll(w.Body)
	return w.Code, string(b)
}

func TestWhoMayUseTheNewRoutes(t *testing.T) {
	f := newAPI(t)
	scan := "/api/table-mappings/" + f.mapping + "/scan-settings"
	settings := `{"scan_strategy":"full","full_reconcile_every_n_runs":20}`
	const (
		no      = http.StatusForbidden
		ok      = http.StatusOK
		missing = http.StatusNotFound
	)
	for _, c := range []struct {
		method, path, body    string
		viewer, editor, admin int
	}{
		{"PUT", scan, settings, no, ok, ok},
		{"GET", "/api/settings/retention/archives", "", no, no, ok},
		{"GET", "/api/settings/retention/archives/findiff-diff-events-1.zip", "", no, no, missing},
		{"GET", "/api/settings/retention", "", no, no, ok},
		{"GET", "/api/notices/unticked-columns", "", no, ok, ok},
		{"DELETE", "/api/notices/unticked-columns", "", no, ok, ok},
		{"GET", "/api/databases/" + f.db + "/diff-events?table_name=rates&row_key=pk:1", "", ok, ok, ok}, // row history
	} {
		for role, want := range map[string]int{"": http.StatusUnauthorized, auth.RoleViewer: c.viewer, auth.RoleEditor: c.editor, auth.RoleAdmin: c.admin} {
			if got, body := f.call(f.ctx, role, c.method, c.path, c.body); got != want {
				t.Errorf("%s %s as %q: %d, want %d (%s)", c.method, c.path, role, got, want, body)
			}
		}
	}
}

func TestScanSettingsAreChecked(t *testing.T) {
	f := newAPI(t)
	path := "/api/table-mappings/" + f.mapping + "/scan-settings"
	for body, want := range map[string]int{
		`{"scan_strategy":"watermark","watermark_column":"updated_at","full_reconcile_every_n_runs":20}`:             200,
		`{"scan_strategy":"watermark","watermark_column":"no_such","full_reconcile_every_n_runs":20}`:                400,
		`{"scan_strategy":"watermark","watermark_column":"","full_reconcile_every_n_runs":20}`:                       400,
		`{"scan_strategy":"pg_logical","full_reconcile_every_n_runs":20}`:                                            400,
		`{"scan_strategy":"full","full_reconcile_every_n_runs":20,"snapshot_interval_seconds":59}`:                   400,
		`{"scan_strategy":"full","full_reconcile_every_n_runs":20,"snapshot_interval_seconds":60}`:                   200,
		`{"scan_strategy":"full","full_reconcile_every_n_runs":20,"snapshot_interval_seconds":2592000}`:              200,
		`{"scan_strategy":"full","full_reconcile_every_n_runs":20,"snapshot_interval_seconds":2592001}`:              400,
		`{"scan_strategy":"watermark","watermark_column":"RATE; drop table rates","full_reconcile_every_n_runs":20}`: 400,
	} {
		if got, answer := f.call(f.ctx, auth.RoleEditor, "PUT", path, body); got != want {
			t.Errorf("%s: %d, want %d (%s)", body, got, want, answer)
		}
	}
	if got, _ := f.call(f.ctx, auth.RoleEditor, "PUT", "/api/table-mappings/none/scan-settings", `{"scan_strategy":"full","full_reconcile_every_n_runs":20}`); got != 404 {
		t.Errorf("unknown table: %d", got)
	}
}

func TestArchivesCanOnlyBeReadByTheirName(t *testing.T) {
	f := newAPI(t)
	dir := filepath.Join(f.dir, "exports")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const name = "findiff-diff-events-20260101-020000.zip"
	for _, file := range []string{name, "notes.zip", name + ".part"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte("content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/settings/retention/archives"
	if _, body := f.call(f.ctx, auth.RoleAdmin, "GET", base, ""); strings.Count(body, `"name"`) != 1 || !strings.Contains(body, name) {
		t.Fatalf("list: %s", body)
	}
	for file, want := range map[string]int{name: 200, "notes.zip": 404, name + ".part": 404, "..%2Ffindiff.db": 404, "findiff-diff-events-..%2F..%2Ffindiff.db": 404} {
		if got, body := f.call(f.ctx, auth.RoleAdmin, "GET", base+"/"+file, ""); got != want || (want == 200 && body != "content") {
			t.Errorf("%s: %d %q, want %d", file, got, body, want)
		}
	}

	// Who took an archive away is in the audit log, also who tried; looking at the list is not.
	f.call(f.ctx, auth.RoleViewer, "GET", base+"/"+name, "")
	entries, err := f.st.ListAuditEntries(f.ctx, store.AuditFilter{Method: "GET", Route: base, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var taken, refused int
	for _, e := range entries {
		if !strings.Contains(e.Params, name+`"`) {
			continue
		}
		if e.ActorName == "" {
			t.Errorf("without a name: %+v", e)
		}
		switch e.Status {
		case http.StatusOK:
			taken++
		case http.StatusForbidden:
			refused++
		}
	}
	if taken != 1 || refused != 1 || len(entries) != 6 {
		t.Errorf("audit log: %d downloads, %d refused, of %d entries: %+v", taken, refused, len(entries), entries)
	}
}

func TestTheArchiveFolderStaysRelativeToTheDataFolder(t *testing.T) {
	f := newAPI(t)
	folder := func() string {
		_, body := f.call(f.ctx, auth.RoleAdmin, "GET", "/api/settings/retention", "")
		var got retentionSettingsResponse
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return got.ExportDir
	}
	if got := folder(); got != "exports" {
		t.Fatalf("shown as %q", got)
	}
	elsewhere := t.TempDir()
	for typed, want := range map[string]string{"exports": "exports", "./old": "old", filepath.Join(f.dir, "exports"): "exports", elsewhere: elsewhere} {
		body, _ := json.Marshal(retentionSettingsResponse{RetentionDays: 90, ExportBeforePrune: true, ExportDir: typed})
		if code, answer := f.call(f.ctx, auth.RoleAdmin, "PUT", "/api/settings/retention", string(body)); code != 200 {
			t.Fatalf("%d %s", code, answer)
		}
		stored, _, _ := f.st.GetSetting(f.ctx, retention.SettingsKeyExportDir)
		if stored != want || folder() != want {
			t.Errorf("%q is stored as %q and shown as %q, want %q", typed, stored, folder(), want)
		}
	}
}

// Closing the browser cancels the request, not the scan.
func TestAManualScanOutlivesTheBrowser(t *testing.T) {
	f := newAPI(t)
	path := "/api/databases/" + f.db + "/snapshot"
	// Enough rows for a scan of several pages, so that it is still busy when the browser goes.
	if _, err := f.src.Exec(`WITH RECURSIVE n(i) AS (SELECT 2 UNION ALL SELECT i+1 FROM n WHERE i < 40000) INSERT INTO rates (id, rate) SELECT i, 1 FROM n`); err != nil {
		t.Fatal(err)
	}
	if code, body := f.call(f.ctx, auth.RoleEditor, "POST", path, ""); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if _, err := f.src.Exec(`UPDATE rates SET rate = 9 WHERE id = 40000`); err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(f.ctx)
	time.AfterFunc(30*time.Millisecond, cancel)
	if code, body := f.call(gone, auth.RoleEditor, "POST", path, ""); code != 200 || gone.Err() == nil || strings.Contains(body, `"error"`) {
		t.Fatalf("%d %s (browser gone: %v)", code, body, gone.Err())
	}
	evs, err := f.st.ListDiffEvents(f.ctx, store.DiffEventFilter{DatabaseID: f.db})
	if err != nil || len(evs) != 1 {
		t.Fatalf("%d changes, %v", len(evs), err)
	}
}

func TestTheFirstRunMustBeInTheFuture(t *testing.T) {
	f := newAPI(t)
	for in, want := range map[time.Duration]int{-time.Minute: 400, time.Hour: 201} {
		at := time.Now().Add(in).UTC().Truncate(time.Second)
		body := `{"name":"nightly","kind":"export","database_id":"` + f.db + `","interval_minutes":1440,"enabled":true,"first_run_at":"` + at.Format(time.RFC3339) + `"}`
		code, answer := f.call(f.ctx, auth.RoleAdmin, "POST", "/api/dump-schedules", body)
		if code != want {
			t.Fatalf("%v from now: %d %s", in, code, answer)
		}
		if code == 201 {
			list, _ := f.st.ListDumpSchedules(f.ctx)
			if len(list) != 1 || !list[0].NextRunAt.Equal(at) {
				t.Fatalf("%+v, want the first run at %v", list, at)
			}
		}
	}
}

func TestTheNoticeAboutUntickedColumnsIsShownOnce(t *testing.T) {
	f := newAPI(t)
	if _, err := f.st.UpsertColumnMapping(f.ctx, store.ColumnMapping{TableMappingID: f.mapping, RawColumnName: "rate", IsMonitored: false}); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		_, body := f.call(f.ctx, auth.RoleEditor, "GET", "/api/notices/unticked-columns", "")
		return strings.TrimSpace(body)
	}
	start := func() {
		if err := f.st.NoteUntickedColumns(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	start() // the first start after the upgrade
	if got := read(); got != `[{"database":"prod","table":"rates","column":"rate"}]` {
		t.Fatalf("got %s", got)
	}
	f.call(f.ctx, auth.RoleEditor, "DELETE", "/api/notices/unticked-columns", "")
	start()
	if got := read(); got != "[]" {
		t.Fatalf("shown again: %s", got)
	}
}
