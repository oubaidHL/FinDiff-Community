// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/csv"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestCSVSafe(t *testing.T) {
	cases := map[string]string{
		"":              "",
		"TBL_LOANS":     "TBL_LOANS",
		"=SUM(A1:A9)":   "'=SUM(A1:A9)",
		"+1":            "'+1",
		"-2":            "'-2",
		"@cmd":          "'@cmd",
		"\tx":           "'\tx",
		`{"a":"=1"}`:    `{"a":"=1"}`, // JSON starts with { so it is already inert
		"normal = text": "normal = text",
	}
	for in, want := range cases {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExportRow(t *testing.T) {
	e := store.DiffEvent{
		DetectedAt:    time.Date(2026, 10, 17, 10, 30, 0, 0, time.FixedZone("CEST", 2*3600)),
		TableName:     "=EVIL",
		ChangeType:    "UPDATE",
		RowPrimaryKey: "42",
		Expected:      true,
	}
	row := exportRow(e)
	if row[0] != "2026-10-17T08:30:00Z" {
		t.Errorf("timestamp should be UTC RFC3339, got %q", row[0])
	}
	if row[1] != "'=EVIL" {
		t.Errorf("table name not neutralised: %q", row[1])
	}
	if row[5] != "true" {
		t.Errorf("expected flag = %q", row[5])
	}
}

// slowDownload records a change as soon as the download has begun.
type slowDownload struct {
	*httptest.ResponseRecorder
	begun func()
}

func (d *slowDownload) Write(b []byte) (int, error) {
	if d.begun != nil {
		d.begun()
		d.begun = nil
	}
	return d.ResponseRecorder.Write(b)
}

func TestExportShowsEmptyValuesAndStopsAtItsStart(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db, _ := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "d", EngineType: "sqlite", ConnectionStringEncrypted: "x"})
	add := func(at time.Time) {
		if err := st.InsertDiffEvent(ctx, &store.DiffEvent{DatabaseID: db, TableName: "t", ChangeType: "UPDATE", RowPrimaryKey: "pk:\x00NULL\x00\x1f",
			OldValuesJSON: `{"v":"\u0000NULL\u0000"}`, NewValuesJSON: `{"v":"1"}`, DetectedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	add(time.Now().UTC().Add(-time.Minute))
	w := &slowDownload{ResponseRecorder: httptest.NewRecorder(), begun: func() { add(time.Now().UTC().Add(2 * time.Second)) }}
	(&Server{store: st}).handleExportDiffEvents(w, httptest.NewRequest("GET", "/api/diff-events/export", nil))
	lines, err := csv.NewReader(w.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("%d lines, want the title and one change", len(lines))
	}
	if key, old := lines[1][4], lines[1][10]; key != "pk:NULL\x1f" || old != `{"v":null}` {
		t.Errorf("key %q, old values %q", key, old)
	}
}
