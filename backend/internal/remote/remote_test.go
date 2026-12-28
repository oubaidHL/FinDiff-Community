// SPDX-License-Identifier: AGPL-3.0-only

package remote

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJoinRefusesEscapes(t *testing.T) {
	for _, bad := range []string{"../x", "a/../../x", "", "/", ".."} {
		if _, err := join("pre", bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if k, _ := join("/backups/", "db/a.fdump"); k != "backups/db/a.fdump" {
		t.Fatalf("got %q", k)
	}
	if k, _ := join("", "a.fdump"); k != "a.fdump" {
		t.Fatalf("got %q", k)
	}
}

func TestValidate(t *testing.T) {
	bad := []Config{
		{Kind: "s3", Bucket: "b", AccessKey: "a", SecretKey: "s"},                         // AWS needs a region
		{Kind: "s3", Bucket: "b", AccessKey: "a", SecretKey: "s", Endpoint: "minio:9000"}, // scheme missing
		{Kind: "azure", Account: "a", Container: "c"},
		{Kind: "sftp", Host: "h", User: "u"},
		{Kind: "folder", Path: "relative/dir"},
		{Kind: "folder", Path: "/mnt/nas", Prefix: "../other"},
		{Kind: "folder", Path: "/mnt/nas", Prefix: "/a/../../other/"},
		{Kind: "ftp"},
	}
	for i, c := range bad {
		if c.Validate() == nil {
			t.Errorf("config %d accepted: %+v", i, c)
		}
	}
	good := []Config{
		{Kind: "s3", Bucket: "b", AccessKey: "a", SecretKey: "s", Region: "eu-west-3"},
		{Kind: "s3", Bucket: "b", AccessKey: "a", SecretKey: "s", Endpoint: "https://x.r2.cloudflarestorage.com"},
		{Kind: "azure", Account: "a", AccountKey: "k", Container: "c"},
		{Kind: "sftp", Host: "nas", User: "u", Password: "p"},
		{Kind: "folder", Path: "/mnt/nas"},
		{Kind: "folder", Path: "/mnt/nas", Prefix: "/"},
		{Kind: "folder", Path: "/mnt/nas", Prefix: "/findiff/v1..2/"},
	}
	for i, c := range good {
		if err := c.Validate(); err != nil {
			t.Errorf("config %d refused: %v", i, err)
		}
	}
}

func TestSecretsNeverLeaveAndSurviveAnEdit(t *testing.T) {
	c := Config{Kind: "s3", Bucket: "b", AccessKey: "AK", SecretKey: "topsecret", Password: "pw"}
	red, set := c.Redacted()
	if red.SecretKey != "" || red.Password != "" || !set["secret_key"] || !set["password"] || set["account_key"] {
		t.Fatalf("redacted=%+v set=%v", red, set)
	}
	edited := Config{Kind: "s3", Bucket: "other", AccessKey: "AK"}.MergeSecrets(c)
	if edited.SecretKey != "topsecret" || edited.Bucket != "other" {
		t.Fatalf("merge lost the secret or the edit: %+v", edited)
	}
	if (Config{SecretKey: "new"}).MergeSecrets(c).SecretKey != "new" {
		t.Fatal("a new secret must replace the old one")
	}
	for _, moved := range []Config{{Kind: "s3", Endpoint: "https://other.example"}, {Kind: "sftp", Host: "other.example"}, {Kind: "sftp", Port: 2222}, {Kind: "azure", Account: "other"}} {
		if m := moved.MergeSecrets(c); m.SecretKey != "" || m.Password != "" {
			t.Fatalf("a stored secret would be sent to another server: %+v", moved)
		}
	}
}

func TestFolderStore(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s, _, err := Open(ctx, Config{Kind: KindFolder, Path: dir, Prefix: "findiff"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Probe(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "erp/erp-1.fdump", strings.NewReader("hello"), 5); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "erp/erp-2.fdump", strings.NewReader("world!"), -1); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "findiff", "erp", "erp-1.fdump"))
	if string(b) != "hello" {
		t.Fatalf("content %q", b)
	}
	objs, err := s.List(ctx, "erp/")
	if err != nil || len(objs) != 2 {
		t.Fatalf("list: %v %+v", err, objs)
	}
	if err := s.Delete(ctx, "erp/erp-1.fdump"); err != nil {
		t.Fatal(err)
	}
	if objs, _ = s.List(ctx, "erp/"); len(objs) != 1 || objs[0].Key != "erp/erp-2.fdump" {
		t.Fatalf("after delete: %+v", objs)
	}
	if err := s.Put(ctx, "../escape", strings.NewReader("x"), 1); err == nil {
		t.Fatal("a key that climbs out of the folder was accepted")
	}
	if _, _, err := Open(ctx, Config{Kind: KindFolder, Path: filepath.Join(dir, "missing")}); err == nil {
		t.Fatal("a missing folder was accepted")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestFailedCopyLeavesNoPartialFile(t *testing.T) {
	dir := t.TempDir()
	s, _, _ := Open(context.Background(), Config{Kind: KindFolder, Path: dir})
	if err := s.Put(context.Background(), "a.fdump", failingReader{}, -1); err == nil {
		t.Fatal("expected an error")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}
