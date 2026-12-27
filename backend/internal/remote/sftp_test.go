// SPDX-License-Identifier: AGPL-3.0-only

package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// startSFTP runs a real SSH + SFTP server in-process, serving dir. It returns its address and host key fingerprint.
func startSFTP(t *testing.T, dir string) (host string, port int, fp string) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	cfg := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if c.User() == "user" && string(p) == "pass" {
			return nil, nil
		}
		return nil, os.ErrPermission
	}}
	cfg.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			nc, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nch := range chans {
					if nch.ChannelType() != "session" {
						nch.Reject(ssh.UnknownChannelType, "no")
						continue
					}
					ch, creqs, _ := nch.Accept()
					go func() {
						for r := range creqs {
							ok := r.Type == "subsystem" && strings.Contains(string(r.Payload), "sftp")
							r.Reply(ok, nil)
							if ok {
								srv, _ := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
								srv.Serve()
								ch.Close()
							}
						}
					}()
				}
			}()
		}
	}()
	addr := l.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port, fingerprint(signer.PublicKey())
}

func TestSFTPStoreAndHostKeyPinning(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	host, port, fp := startSFTP(t, dir)
	cfg := Config{Kind: KindSFTP, Host: host, Port: port, User: "user", Password: "pass", RemoteDir: dir, Prefix: "findiff"}

	// first contact: nothing pinned yet, so the fingerprint is handed back for the admin to keep
	s, seen, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if seen != fp {
		t.Fatalf("fingerprint %q, want %q", seen, fp)
	}
	if err := Probe(ctx, s); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if err := s.Put(ctx, "erp/erp-1.fdump", strings.NewReader("hello"), 5); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "erp/erp-1.fdump", strings.NewReader("replaced"), 8); err != nil { // overwrite must work
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "findiff", "erp", "erp-1.fdump"))
	if string(b) != "replaced" {
		t.Fatalf("content %q", b)
	}
	objs, err := s.List(ctx, "erp/")
	if err != nil || len(objs) != 1 || objs[0].Key != "erp/erp-1.fdump" {
		t.Fatalf("list %v %+v", err, objs)
	}
	if err := s.Delete(ctx, "erp/erp-1.fdump"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// pinned: same server accepted and nothing new to report
	cfg.HostKey = fp
	s, seen, err = Open(ctx, cfg)
	if err != nil || seen != "" {
		t.Fatalf("pinned open: %v %q", err, seen)
	}
	s.Close()

	// a different key than the pinned one must stop the transfer
	cfg.HostKey = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if _, _, err := Open(ctx, cfg); err == nil || !strings.Contains(err.Error(), "host key changed") {
		t.Fatalf("a changed host key was accepted: %v", err)
	}
	cfg.HostKey, cfg.Password = fp, "wrong"
	if _, _, err := Open(ctx, cfg); err == nil {
		t.Fatal("wrong password accepted")
	}
}
