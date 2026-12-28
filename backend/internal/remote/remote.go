// SPDX-License-Identifier: AGPL-3.0-only

// Package remote copies finished dump files to storage the company controls: an S3-compatible
// bucket (AWS, Cloudflare R2, MinIO, Backblaze, Wasabi, ...), Azure Blob Storage, an SFTP server
// (most NAS devices) or a folder (a mounted share). Nothing here knows about dumps: a Store
// just writes, lists and deletes named objects under a prefix.
package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	KindS3     = "s3"
	KindAzure  = "azure"
	KindSFTP   = "sftp"
	KindFolder = "folder"
)

// Config holds the settings of one destination. Only the fields of its Kind are used.
// Secret fields (SecretKey, AccountKey, Password, PrivateKey) are never sent back to the UI.
type Config struct {
	Kind   string `json:"kind"`
	Prefix string `json:"prefix,omitempty"` // folder inside the bucket/container/share

	// s3
	Endpoint  string `json:"endpoint,omitempty"` // empty = AWS
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
	AccessKey string `json:"access_key,omitempty"`
	SecretKey string `json:"secret_key,omitempty"`
	PathStyle bool   `json:"path_style,omitempty"`

	// azure
	Account    string `json:"account,omitempty"`
	AccountKey string `json:"account_key,omitempty"`
	Container  string `json:"container,omitempty"`
	// Endpoint above overrides https://<account>.blob.core.windows.net (Azurite, sovereign clouds).

	// sftp
	Host       string `json:"host,omitempty"`
	Port       int    `json:"port,omitempty"`
	User       string `json:"user,omitempty"`
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	HostKey    string `json:"host_key,omitempty"` // SHA256:... fingerprint; pinned on first successful test
	RemoteDir  string `json:"remote_dir,omitempty"`

	// folder
	Path string `json:"path,omitempty"` // absolute directory
}

// SecretFields lists the JSON names that must be redacted before a config leaves the server.
var SecretFields = []string{"secret_key", "account_key", "password", "private_key"}

// Object is one stored file.
type Object struct {
	Key     string // relative to the destination's prefix
	Size    int64
	ModTime time.Time
}

type Store interface {
	// Put writes key from r. size is -1 when unknown.
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	List(ctx context.Context, prefix string) ([]Object, error)
	Delete(ctx context.Context, key string) error
	Close() error
}

// Open validates the config and returns a connected Store.
func Open(ctx context.Context, c Config) (Store, string, error) {
	if err := c.Validate(); err != nil {
		return nil, "", err
	}
	switch c.Kind {
	case KindS3:
		s, err := openS3(ctx, c)
		return s, "", err
	case KindAzure:
		s, err := openAzure(c)
		return s, "", err
	case KindSFTP:
		return openSFTP(ctx, c)
	case KindFolder:
		s, err := openFolder(c)
		return s, "", err
	}
	return nil, "", fmt.Errorf("unknown destination kind %q", c.Kind)
}

// Validate checks the fields a kind needs, with messages written for the person filling the form.
func (c Config) Validate() error {
	need := func(v, what string) error {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("%s is required", what)
		}
		return nil
	}
	var errs []error
	switch c.Kind {
	case KindS3:
		errs = append(errs, need(c.Bucket, "the bucket"), need(c.AccessKey, "the access key"), need(c.SecretKey, "the secret key"))
		if c.Endpoint == "" && c.Region == "" {
			errs = append(errs, errors.New("the region is required for AWS S3"))
		}
		if c.Endpoint != "" && !strings.HasPrefix(c.Endpoint, "http://") && !strings.HasPrefix(c.Endpoint, "https://") {
			errs = append(errs, errors.New("the endpoint must start with http:// or https://"))
		}
	case KindAzure:
		errs = append(errs, need(c.Account, "the storage account"), need(c.AccountKey, "the account key"), need(c.Container, "the container"))
	case KindSFTP:
		errs = append(errs, need(c.Host, "the host"), need(c.User, "the user"))
		if c.Password == "" && c.PrivateKey == "" {
			errs = append(errs, errors.New("a password or a private key is required"))
		}
		if c.Port < 0 || c.Port > 65535 {
			errs = append(errs, errors.New("the port is out of range"))
		}
	case KindFolder:
		if !path.IsAbs(c.Path) {
			errs = append(errs, errors.New("the folder must be an absolute path, e.g. /mnt/nas/backups"))
		}
		if p := strings.Trim(c.Prefix, "/"); p != "" && !filepath.IsLocal(filepath.FromSlash(p)) {
			errs = append(errs, errors.New("the folder inside must stay in the chosen folder: leave out \"..\""))
		}
	default:
		return fmt.Errorf("kind must be one of s3, azure, sftp, folder")
	}
	return errors.Join(errs...)
}

// Redacted returns the config with every secret blanked and reports which secrets are set,
// so the form can show "unchanged" without ever receiving the value.
func (c Config) Redacted() (Config, map[string]bool) {
	set := map[string]bool{
		"secret_key": c.SecretKey != "", "account_key": c.AccountKey != "", "password": c.Password != "", "private_key": c.PrivateKey != "",
	}
	c.SecretKey, c.AccountKey, c.Password, c.PrivateKey = "", "", "", ""
	return c, set
}

// MergeSecrets fills the secrets an edit left empty from the stored config, but
// only for the same server and port: a stored password must not be sent to a new address
// just because someone typed one. Validate then asks for the secret again.
func (c Config) MergeSecrets(old Config) Config {
	if c.Endpoint != old.Endpoint || c.Host != old.Host || c.Port != old.Port || c.Account != old.Account {
		return c
	}
	if c.SecretKey == "" {
		c.SecretKey = old.SecretKey
	}
	if c.AccountKey == "" {
		c.AccountKey = old.AccountKey
	}
	if c.Password == "" {
		c.Password = old.Password
	}
	if c.PrivateKey == "" {
		c.PrivateKey = old.PrivateKey
	}
	return c
}

// join builds the full key under the configured prefix, refusing anything that could climb out of it.
func join(prefix, key string) (string, error) {
	clean := path.Clean("/" + key)
	if clean == "/" || strings.Contains(key, "..") {
		return "", fmt.Errorf("invalid object name %q", key)
	}
	p := strings.Trim(prefix, "/")
	if p == "" {
		return strings.TrimPrefix(clean, "/"), nil
	}
	return p + clean, nil
}

// Probe proves a destination works end to end: it writes a small object, lists it, reads the
// listing back and deletes it. A destination that only lets you connect would pass a simple
// ping and then fail at the first real dump.
func Probe(ctx context.Context, s Store) error {
	key := fmt.Sprintf(".findiff-probe-%d.txt", time.Now().UnixNano())
	body := "FinDiff connection test\n"
	if err := s.Put(ctx, key, strings.NewReader(body), int64(len(body))); err != nil {
		return fmt.Errorf("writing a test file: %w", err)
	}
	objs, err := s.List(ctx, ".findiff-probe-")
	if err != nil {
		_ = s.Delete(ctx, key)
		return fmt.Errorf("listing files: %w", err)
	}
	found := false
	for _, o := range objs {
		if o.Key == key {
			found = true
		}
	}
	if err := s.Delete(ctx, key); err != nil {
		return fmt.Errorf("deleting the test file (retention needs delete rights): %w", err)
	}
	if !found {
		return errors.New("the test file was written but not found when listing")
	}
	return nil
}
