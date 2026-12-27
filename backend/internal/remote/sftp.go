// SPDX-License-Identifier: AGPL-3.0-only

package remote

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type sftpStore struct {
	c   Config
	ssh *ssh.Client
	cl  *sftp.Client
}

func fingerprint(k ssh.PublicKey) string {
	h := sha256.Sum256(k.Marshal())
	return "SHA256:" + strings.TrimRight(base64.StdEncoding.EncodeToString(h[:]), "=")
}

// openSFTP pins the server's host key: with none stored it accepts the one presented and returns
// its fingerprint for the caller to save (trust on first use, shown to the administrator);
// with one stored a different key is refused, which is what stops a man in the middle.
func openSFTP(ctx context.Context, c Config) (*sftpStore, string, error) {
	var methods []ssh.AuthMethod
	if c.PrivateKey != "" {
		signer, err := ssh.ParsePrivateKey([]byte(c.PrivateKey))
		if err != nil {
			return nil, "", fmt.Errorf("the private key is not valid (unencrypted OpenSSH/PEM keys only): %w", err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if c.Password != "" {
		methods = append(methods, ssh.Password(c.Password))
	}
	seen := ""
	cfg := &ssh.ClientConfig{
		User: c.User,
		Auth: methods,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fp := fingerprint(key)
			if c.HostKey != "" && c.HostKey != fp {
				return fmt.Errorf("the server's host key changed (now %s, pinned %s): refusing to send data. If the server was reinstalled, edit the destination and clear the host key", fp, c.HostKey)
			}
			seen = fp
			return nil
		},
		Timeout: 15 * time.Second,
	}
	port := c.Port
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(port))
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, "", fmt.Errorf("cannot reach %s: %w", addr, err)
	}
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		return nil, "", fmt.Errorf("ssh: %w", err)
	}
	client := ssh.NewClient(sc, chans, reqs)
	cl, err := sftp.NewClient(client)
	if err != nil {
		client.Close()
		return nil, "", fmt.Errorf("the server does not offer SFTP: %w", err)
	}
	s := &sftpStore{c: c, ssh: client, cl: cl}
	if c.HostKey != "" {
		seen = ""
	}
	return s, seen, nil
}

func (s *sftpStore) full(key string) (string, error) {
	k, err := join(path.Join("/", s.c.RemoteDir, s.c.Prefix), key)
	if err != nil {
		return "", err
	}
	return "/" + strings.TrimPrefix(k, "/"), nil
}

func (s *sftpStore) Put(ctx context.Context, key string, r io.Reader, _ int64) error {
	p, err := s.full(key)
	if err != nil {
		return err
	}
	if err := s.cl.MkdirAll(path.Dir(p)); err != nil {
		return fmt.Errorf("creating %s: %w", path.Dir(p), err)
	}
	tmp := p + ".part"
	f, err := s.cl.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, &ctxReader{ctx, r}); err != nil {
		f.Close()
		_ = s.cl.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = s.cl.Remove(tmp)
		return err
	}
	_ = s.cl.Remove(p) // PosixRename is not available everywhere; plain Rename will not overwrite
	return s.cl.Rename(tmp, p)
}

func (s *sftpStore) List(ctx context.Context, prefix string) ([]Object, error) {
	base, err := s.full("x")
	if err != nil {
		return nil, err
	}
	base = path.Dir(base)
	var out []Object
	w := s.cl.Walk(base)
	for w.Step() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if w.Err() != nil {
			continue // a missing folder just means nothing is stored yet
		}
		if w.Stat().IsDir() || strings.HasSuffix(w.Path(), ".part") {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(w.Path(), base), "/")
		if strings.HasPrefix(rel, strings.TrimPrefix(prefix, "/")) {
			out = append(out, Object{Key: rel, Size: w.Stat().Size(), ModTime: w.Stat().ModTime()})
		}
	}
	return out, nil
}

func (s *sftpStore) Delete(_ context.Context, key string) error {
	p, err := s.full(key)
	if err != nil {
		return err
	}
	return s.cl.Remove(p)
}

func (s *sftpStore) Close() error {
	s.cl.Close()
	return s.ssh.Close()
}
