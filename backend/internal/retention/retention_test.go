// SPDX-License-Identifier: AGPL-3.0-only

package retention

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

func setup(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	db, err := s.CreateMonitoredDatabase(context.Background(), store.MonitoredDatabase{Name: "d", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 900})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO diff_events (id, database_id, table_name, change_type, row_primary_key, detected_at) VALUES ('old', ?, 't', 'UPDATE', 'id=1', ?)`, db, time.Now().UTC().AddDate(-1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func events(t *testing.T, s *store.Store) (n int) {
	t.Helper()
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM diff_events`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPruneKeepsAnArchiveInTheDataFolder(t *testing.T) {
	s, dir := setup(t)
	ctx := context.Background()
	// what older versions stored; it must not depend on the working directory
	_ = s.SetSetting(ctx, SettingsKeyExportDir, "./exports")
	res, err := Prune(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(res.ExportedFile) != filepath.Join(dir, "exports") || events(t, s) != 0 {
		t.Fatalf("archive %q, %d events left", res.ExportedFile, events(t, s))
	}
	list, err := ListArchives(ctx, s)
	if err != nil || len(list) != 1 || list[0].Name != filepath.Base(res.ExportedFile) {
		t.Fatalf("archives %+v, %v", list, err)
	}
	f, err := OpenArchive(ctx, s, list[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, bad := range []string{"../findiff.db", "findiff.db", archivePrefix + "../../findiff.zip", ""} {
		if _, err := OpenArchive(ctx, s, bad); err == nil {
			t.Errorf("%q was opened", bad)
		}
	}
}

func TestNothingIsDeletedWithoutTheArchive(t *testing.T) {
	s, dir := setup(t)
	blocked := filepath.Join(dir, "file")
	_ = os.WriteFile(blocked, nil, 0o600)
	_ = s.SetSetting(context.Background(), SettingsKeyExportDir, blocked)
	if _, err := Prune(context.Background(), s); err == nil || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("got %v", err)
	}
	if events(t, s) != 1 {
		t.Fatal("history was deleted although the archive failed")
	}
}

func TestArchiveCanBeTurnedOff(t *testing.T) {
	s, _ := setup(t)
	_ = s.SetSetting(context.Background(), SettingsKeyExportBeforePrune, "false")
	res, err := Prune(context.Background(), s)
	if err != nil || res.ExportedFile != "" || events(t, s) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
}

func TestTheArchiveKeepsWhatPeopleWrote(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	acknowledged, who, ticket := store.ReviewAcknowledged, "ann", "OPS-7"
	if err := s.UpsertEventReview(ctx, "old", store.EventReviewUpdate{Status: &acknowledged, Assignee: &who, TicketRef: &ticket}, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddEventComment(ctx, "old", "ann", "approved by phone"); err != nil {
		t.Fatal(err)
	}
	res, err := Prune(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(res.ExportedFile)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, name := range []string{"diff_events.json", "diff_events.csv"} {
		f, err := zr.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		content, _ := io.ReadAll(f)
		for _, want := range []string{acknowledged, who, ticket, "bob", "approved by phone"} {
			if !strings.Contains(string(content), want) {
				t.Errorf("%s has no %q:\n%s", name, want, content)
			}
		}
	}
}

// brokenDisk accepts a little and then is full.
type brokenDisk struct{ left int }

func (d *brokenDisk) Write(p []byte) (int, error) {
	if d.left -= len(p); d.left < 0 {
		return 0, errors.New("no space left on device")
	}
	return len(p), nil
}

func TestABrokenArchiveIsNotListed(t *testing.T) {
	if err := writeArchive(&brokenDisk{left: 10}, []store.DiffEvent{{ID: "a"}}, nil); err == nil {
		t.Fatal("a full disk was not noticed")
	}
	// The last step fails: a folder already has the archive's name for every second of this test.
	s, dir := setup(t)
	exports := filepath.Join(dir, "exports")
	left := archivePrefix + "20200101-000000.zip" + unfinished // from an attempt that was killed
	if err := os.MkdirAll(exports, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exports, left), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if err := os.Mkdir(filepath.Join(exports, archivePrefix+time.Now().Add(time.Duration(i)*time.Second).Format("20060102-150405")+".zip"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Prune(context.Background(), s); err == nil || events(t, s) != 1 {
		t.Fatalf("%v, %d changes left", err, events(t, s))
	}
	if list, err := ListArchives(context.Background(), s); err != nil || len(list) != 0 {
		t.Fatalf("listed: %+v, %v", list, err)
	}
	if files, _ := filepath.Glob(filepath.Join(exports, "*"+unfinished)); len(files) != 0 {
		t.Fatalf("left behind: %v", files)
	}
}

func TestAFullDiskDeletesNothingAndLeavesNoArchive(t *testing.T) {
	s, dir := setup(t)
	real := toDisk
	defer func() { toDisk = real }()
	toDisk = func(f *os.File) io.Writer {
		_, _ = f.WriteString("PK") // the disk took a part before it was full
		return &brokenDisk{left: 10}
	}
	if _, err := Prune(context.Background(), s); err == nil || !strings.Contains(err.Error(), "no space left") {
		t.Fatalf("the full disk is not named: %v", err)
	}
	if n := events(t, s); n != 1 {
		t.Fatalf("%d changes left, want 1", n)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "exports", "*")); len(files) != 0 {
		t.Fatalf("left behind: %v", files)
	}

	// With room again the same changes are archived and deleted.
	toDisk = real
	result, err := Prune(context.Background(), s)
	if err != nil || result.ExportedFile == "" || events(t, s) != 0 {
		t.Fatalf("%+v, %v, %d changes left", result, err, events(t, s))
	}
}
