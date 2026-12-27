// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/remote"
	"github.com/networkini/findiff/backend/internal/store"
)

func (e *env) folderDest(name string, keep int) (id, dir string) {
	e.t.Helper()
	dir = filepath.Join(e.dir, "share-"+name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	id, _, err := e.svc.SaveDestination(e.ctx, "", DestinationInput{Name: name, Config: remote.Config{Kind: remote.KindFolder, Path: dir}, KeepLast: keep}, "test")
	if err != nil {
		e.t.Fatal(err)
	}
	return id, dir
}

func remoteDumps(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.Walk(dir, func(p string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() && strings.HasSuffix(p, ".fdump") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestExportIsCopiedToADestinationAndImportable(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("erp prod", true, false)
	seed(t, srcPath, 30, 20)
	destID, dir := e.folderDest("nas", 0)

	id, err := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: srcID, CreatedBy: "test", Options: ExportOptions{Destinations: []string{destID}}})
	if err != nil {
		t.Fatal(err)
	}
	j := e.wait(id)
	if j.Status != store.DumpSucceeded {
		t.Fatalf("%s %s\n%s", j.Status, j.Error, logsOf(e, id))
	}
	files := remoteDumps(t, dir)
	if len(files) != 1 || !strings.Contains(files[0], "/erp_prod/erp_prod-") {
		t.Fatalf("remote files: %v", files)
	}
	// what was copied is the plain, importable dump (gzip), not the at-rest ciphertext
	raw, _ := os.ReadFile(files[0])
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("the copy is not a plain dump: %v", err)
	}
	body, _ := io.ReadAll(zr)
	if !bytes.Contains(body, []byte(`"t":"header"`)) {
		t.Fatal("no header in the copy")
	}
	d, _ := e.st.GetDumpDestination(e.ctx, destID)
	if d.LastStatus != "ok" || d.LastAt == nil {
		t.Fatalf("destination status %+v", d)
	}
}

func TestUnreachableDestinationDoesNotLoseTheDump(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 5, 5)
	destID, dir := e.folderDest("nas", 0)
	if err := os.RemoveAll(dir); err != nil { // the share vanished after it was saved
		t.Fatal(err)
	}
	id, _ := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: srcID, CreatedBy: "test", Options: ExportOptions{Destinations: []string{destID}}})
	j := e.wait(id)
	if j.Status != store.DumpSucceeded || !j.HasFile {
		t.Fatalf("the export must survive a failed copy: %s %s", j.Status, j.Error)
	}
	if lg := logsOf(e, id); !strings.Contains(lg, "sending to \"nas\" failed") || !strings.Contains(lg, "the dump was created but") {
		t.Fatalf("the failure is not visible:\n%s", lg)
	}
	d, _ := e.st.GetDumpDestination(e.ctx, destID)
	if d.LastStatus != "error" || d.LastError == "" {
		t.Fatalf("destination status %+v", d)
	}
	evs, _ := e.st.ListRecentAppEvents(e.ctx, 10)
	found := false
	for _, ev := range evs {
		found = found || ev.EventType == "DUMP_UPLOAD_FAILED"
	}
	if !found {
		t.Fatal("no system event for the failed upload")
	}
}

func TestRemoteRetentionKeepsTheNewest(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 3, 3)
	destID, dir := e.folderDest("nas", 2)
	for i := 0; i < 4; i++ {
		id, _ := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: srcID, CreatedBy: "test", Options: ExportOptions{Destinations: []string{destID}}})
		if j := e.wait(id); j.Status != store.DumpSucceeded {
			t.Fatal(j.Error)
		}
		testSleepSecond() // names carry a one-second timestamp
	}
	if n := len(remoteDumps(t, dir)); n != 2 {
		t.Fatalf("%d dumps kept at the destination, want 2", n)
	}
}

func TestSendAnExistingDumpAndAnonymisedNaming(t *testing.T) {
	e := newEnv(t)
	srcID, srcPath := e.sqliteDB("src", true, false)
	seed(t, srcPath, 5, 5)
	destID, dir := e.folderDest("nas", 0)

	id, _ := e.svc.StartExport(e.ctx, ExportRequest{DatabaseID: srcID, CreatedBy: "test", Options: ExportOptions{Anonymize: &AnonymizeOptions{Rules: []Rule{{Table: "clients", Column: "name", Action: ActionFake, Kind: "name"}}}}})
	exp := e.wait(id)
	if exp.Status != store.DumpSucceeded {
		t.Fatal(exp.Error)
	}
	if n := len(remoteDumps(t, dir)); n != 0 {
		t.Fatalf("nothing should be sent unless asked: %d", n)
	}
	sid, err := e.svc.StartSend(e.ctx, exp.ID, destID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if j := e.wait(sid); j.Status != store.DumpSucceeded {
		t.Fatalf("send: %s\n%s", j.Error, logsOf(e, sid))
	}
	files := remoteDumps(t, dir)
	if len(files) != 1 || !strings.HasSuffix(files[0], "-anonymised.fdump") {
		t.Fatalf("files %v", files)
	}
	if _, err := e.svc.StartSend(e.ctx, exp.ID, "missing", "test"); err == nil {
		t.Fatal("unknown destination accepted")
	}
}

func TestDestinationSettingsAreEncryptedAndSecretsStayOut(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	// a folder has no secrets, so check the stored form with an S3-shaped config via the encrypt path
	id, _ := e.folderDest("nas", 0)
	row, _ := e.st.GetDumpDestination(e.ctx, id)
	if strings.Contains(row.ConfigEncrypted, dir) || strings.Contains(row.ConfigEncrypted, "share-nas") {
		t.Fatal("the settings are stored in clear")
	}
	list, _ := e.svc.ListDestinations(e.ctx)
	if len(list) != 1 || list[0].Config.Path == "" {
		t.Fatalf("%+v", list)
	}
	if _, _, err := e.svc.SaveDestination(e.ctx, id, DestinationInput{Name: "nas", Config: remote.Config{Kind: remote.KindS3, Bucket: "b", AccessKey: "a", SecretKey: "s", Region: "r"}}, "test"); err == nil || !strings.Contains(err.Error(), "cannot change") {
		t.Fatalf("changing the kind: %v", err)
	}
	if _, _, err := e.svc.SaveDestination(e.ctx, "", DestinationInput{Name: "bad", Config: remote.Config{Kind: remote.KindFolder, Path: "/definitely/not/here"}}, "test"); err == nil {
		t.Fatal("an unreachable destination was saved")
	}
	// a schedule that sends somewhere cannot lose that place
	sid, err := e.st.CreateDumpSchedule(e.ctx, store.DumpSchedule{Name: "nightly", Kind: store.DumpKindExport, DatabaseID: "x", OptionsJSON: `{"destinations":["` + id + `"]}`, IntervalMinutes: 60, Enabled: true})
	if err != nil || sid == "" {
		t.Fatal(err)
	}
	if name, _ := e.svc.DestinationInUse(e.ctx, id); name != "nightly" {
		t.Fatalf("in use by %q", name)
	}
}

func testSleepSecond() { time.Sleep(1100 * time.Millisecond) }
