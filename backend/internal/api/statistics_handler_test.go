// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/statswatch"
	"github.com/networkini/findiff/backend/internal/store"
)

func TestStatisticsOverTheAPI(t *testing.T) {
	a := newTestApp(t)
	for _, role := range []string{auth.RoleAdmin, auth.RoleEditor, auth.RoleViewer} {
		a.addUser("u-"+role, role)
	}
	admin, editor, viewer := a.signIn("u-"+auth.RoleAdmin), a.signIn("u-"+auth.RoleEditor), a.signIn("u-"+auth.RoleViewer)
	path := filepath.Join(t.TempDir(), "src.db")
	src, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, err := src.Exec(`create table a(id text primary key); insert into a values ('x'); create table b(id text primary key); insert into b values ('x'); analyze b`); err != nil {
		t.Fatal(err)
	}
	made := a.call(admin, "POST", "/api/databases", `{"name":"d","engine_type":"sqlite","connection_string":"`+path+`"}`)
	var created struct{ ID string }
	if err := json.Unmarshal([]byte(made.body), &created); err != nil || created.ID == "" {
		t.Fatal(made)
	}
	base := "/api/databases/" + created.ID + "/statistics"
	get := func() (v statswatch.View) {
		t.Helper()
		r := a.call(viewer, "GET", base, "")
		if err := json.Unmarshal([]byte(r.body), &v); err != nil || r.status != 200 {
			t.Fatal(r, err)
		}
		return v
	}
	if v := get(); v.Report != nil || v.CheckedAt != nil || !v.Settings.Enabled || v.Settings.Missing {
		t.Fatalf("before the first check: %+v", v)
	}

	for _, c := range [][3]string{{"POST", base + "/check", ""}, {"PUT", base + "/settings", "{}"}, {"POST", base + "/silences", "{}"}, {"DELETE", "/api/statistics-silences/x", ""}} {
		if r := a.call(viewer, c[0], c[1], c[2]); r.status != 403 {
			t.Errorf("a viewer may not %s %s: %d", c[0], c[1], r.status)
		}
	}
	if r := a.call(editor, "PUT", base+"/settings", `{"enabled":true,"interval_minutes":1,"large_rows":1}`); r.status != 400 {
		t.Error(r)
	}
	if r := a.call(editor, "PUT", base+"/settings", `{"enabled":true,"interval_minutes":60,"large_rows":1,"missing":true,"grace_hours":0}`); r.status != 204 {
		t.Fatal(r)
	}
	if _, err := a.store.UpsertTableMapping(context.Background(), store.TableMapping{DatabaseID: created.ID, RawTableName: "a", IsMonitored: true}); err != nil {
		t.Fatal(err)
	}
	if r := a.call(editor, "POST", base+"/check", ""); r.status != 200 {
		t.Fatal(r)
	}
	v := get()
	if v.Report == nil || len(v.Report.Tables) != 2 || !v.Report.Tables[0].Missing || v.Report.Tables[1].Missing || len(v.Findings) != 1 || v.Findings[0].Kind != statswatch.KindMissing {
		t.Fatalf("%+v %+v", v.Report, v.Findings)
	}
	r := a.call(editor, "POST", base+"/silences", `{"kind":"STATS_MISSING","subject":"a","hours":24}`)
	if r.status != 201 {
		t.Fatal(r)
	}
	if v := get(); len(v.Silences) != 1 || v.Silences[0].CreatedBy != "u-"+auth.RoleEditor {
		t.Fatalf("%+v", v.Silences)
	} else if r := a.call(editor, "DELETE", "/api/statistics-silences/"+v.Silences[0].ID, ""); r.status != 204 {
		t.Fatal(r)
	}
	if v := get(); len(v.Silences) != 0 {
		t.Error("still there")
	}
	if r := a.call(viewer, "GET", "/api/databases/nope/statistics", ""); r.status != 404 {
		t.Error(r)
	}
	if r := a.call(admin, "DELETE", "/api/databases/"+created.ID, ""); r.status != 200 {
		t.Fatal(r)
	}
	var left int
	if err := a.store.DB().QueryRow(`SELECT (SELECT COUNT(*) FROM stats_watch) + (SELECT COUNT(*) FROM stats_findings)`).Scan(&left); err != nil || left != 0 {
		t.Error("left behind after the database was deleted:", left, err)
	}
}
