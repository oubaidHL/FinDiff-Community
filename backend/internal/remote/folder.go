// SPDX-License-Identifier: AGPL-3.0-only

package remote

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type folderStore struct{ root string }

func openFolder(c Config) (*folderStore, error) {
	root := filepath.Clean(c.Path)
	st, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("the folder %q is not reachable: %w (is the share mounted inside the container?)", root, err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%q is not a folder", root)
	}
	if c.Prefix != "" {
		root = filepath.Join(root, filepath.FromSlash(strings.Trim(c.Prefix, "/")))
	}
	return &folderStore{root: root}, nil
}

func (f *folderStore) abs(key string) (string, error) {
	k, err := join("", key)
	if err != nil {
		return "", err
	}
	return filepath.Join(f.root, filepath.FromSlash(k)), nil
}

func (f *folderStore) Put(ctx context.Context, key string, r io.Reader, _ int64) error {
	p, err := f.abs(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	// Written under a temporary name and renamed, so a half-copied file is never mistaken for a dump.
	tmp := p + ".part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := io.Copy(out, &ctxReader{ctx, r}); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	ok = true
	return nil
}

func (f *folderStore) List(ctx context.Context, prefix string) ([]Object, error) {
	var out []Object
	err := filepath.Walk(f.root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if info.IsDir() || strings.HasSuffix(p, ".part") {
			return nil
		}
		rel, _ := filepath.Rel(f.root, p)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, strings.TrimPrefix(prefix, "/")) {
			out = append(out, Object{Key: rel, Size: info.Size(), ModTime: info.ModTime()})
		}
		return nil
	})
	return out, err
}

func (f *folderStore) Delete(_ context.Context, key string) error {
	p, err := f.abs(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (f *folderStore) Close() error { return nil }

// ctxReader makes a long copy stop when its job is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
