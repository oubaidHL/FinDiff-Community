// SPDX-License-Identifier: AGPL-3.0-only

package secretref

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveEnv(t *testing.T) {
	t.Setenv("FINDIFF_SECRET_PW", "s3cr&t")
	got, err := Resolve("postgres://u:${env:FINDIFF_SECRET_PW}@h/db")
	if err != nil || got != "postgres://u:s3cr&t@h/db" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestPlainStringUntouched(t *testing.T) {
	in := "postgres://u:p$ss{word}@h/db"
	if got, err := Resolve(in); err != nil || got != in {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestEnvOutsidePrefixRefused(t *testing.T) {
	t.Setenv("FINDIFF_MASTER_KEY", "topsecret")
	for _, name := range []string{"FINDIFF_MASTER_KEY", "HOME", "findiff_secret_x"} {
		got, err := Resolve("x${env:" + name + "}")
		if err == nil || strings.Contains(got, "topsecret") || strings.Contains(err.Error(), "topsecret") {
			t.Fatalf("%s: expected refusal, got %q, %v", name, got, err)
		}
	}
}

func TestMissingEnvIsAnError(t *testing.T) {
	if _, err := Resolve("${env:FINDIFF_SECRET_NOPE_NOT_SET}"); err == nil {
		t.Fatal("expected error")
	}
}

func TestFileResolveTrimsNewline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FINDIFF_SECRETS_DIR", dir)
	os.WriteFile(filepath.Join(dir, "db_password"), []byte("hunter2\n"), 0o600)
	got, err := Resolve("p=${file:db_password}")
	if err != nil || got != "p=hunter2" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFileTraversalRefused(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FINDIFF_SECRETS_DIR", filepath.Join(dir, "secrets"))
	os.MkdirAll(filepath.Join(dir, "secrets"), 0o700)
	os.WriteFile(filepath.Join(dir, "outside"), []byte("leaked"), 0o600)
	for _, name := range []string{"../outside", "/etc/passwd", "..", "sub/x", `..\outside`, ""} {
		got, err := Resolve("${file:" + name + "}")
		if err == nil || strings.Contains(got, "leaked") {
			t.Fatalf("%q: expected refusal, got %q, %v", name, got, err)
		}
	}
}

func TestSymlinkEscapeRefused(t *testing.T) {
	dir := t.TempDir()
	sec := filepath.Join(dir, "secrets")
	os.MkdirAll(sec, 0o700)
	os.WriteFile(filepath.Join(dir, "outside"), []byte("leaked"), 0o600)
	if err := os.Symlink(filepath.Join(dir, "outside"), filepath.Join(sec, "link")); err != nil {
		t.Skip("symlinks unsupported")
	}
	t.Setenv("FINDIFF_SECRETS_DIR", sec)
	if got, err := Resolve("${file:link}"); err == nil || strings.Contains(got, "leaked") {
		t.Fatalf("expected refusal, got %q, %v", got, err)
	}
}

func TestSymlinkInsideAllowed(t *testing.T) {
	// Kubernetes layout: name -> ..data/name, both inside the directory.
	dir := t.TempDir()
	t.Setenv("FINDIFF_SECRETS_DIR", dir)
	os.MkdirAll(filepath.Join(dir, "..data"), 0o700)
	os.WriteFile(filepath.Join(dir, "..data", "pw"), []byte("ok"), 0o600)
	os.Symlink(filepath.Join("..data", "pw"), filepath.Join(dir, "pw"))
	if got, err := Resolve("${file:pw}"); err != nil || got != "ok" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSecretInsideURLCredentialsKeepsItsValue(t *testing.T) {
	for _, secret := range []string{"plain", "a/b+c=", "p@ss:w#rd?", "100%", "${x}", "s p\u00e9"} {
		t.Setenv("FINDIFF_SECRET_PW", secret)
		got, err := Resolve("postgres://${env:FINDIFF_SECRET_PW}:${env:FINDIFF_SECRET_PW}@h:5432/db?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(got)
		if err != nil {
			t.Fatalf("%q: %v", secret, err)
		}
		if pw, _ := u.User.Password(); pw != secret || u.User.Username() != secret || u.Host != "h:5432" {
			t.Errorf("%q came out as %q at %q", secret, pw, u.Host)
		}
	}
	// already escaped by hand, as was needed before: must not be escaped twice
	t.Setenv("FINDIFF_SECRET_PW", "p%40ss")
	if got, _ := Resolve("oracle://u:${env:FINDIFF_SECRET_PW}@h/db"); got != "oracle://u:p%40ss@h/db" {
		t.Errorf("got %q", got)
	}
	// not a URL: MySQL connection strings take the password as it is
	t.Setenv("FINDIFF_SECRET_PW", "a/b@c")
	if got, _ := Resolve("u:${env:FINDIFF_SECRET_PW}@tcp(h:3306)/db"); got != "u:a/b@c@tcp(h:3306)/db" {
		t.Errorf("got %q", got)
	}
}
