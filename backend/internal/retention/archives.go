// SPDX-License-Identifier: AGPL-3.0-only

package retention

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

// archivePrefix is how ExportBeforePrune names its files.
const archivePrefix = "findiff-diff-events-"

type Archive struct {
	Name      string    `json:"name"`
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
}

func isArchiveName(name string) bool {
	return name == filepath.Base(name) && strings.HasPrefix(name, archivePrefix) && strings.HasSuffix(name, ".zip")
}

// ListArchives returns the archives in the current folder, newest first.
func ListArchives(ctx context.Context, s *store.Store) ([]Archive, error) {
	out := []Archive{}
	entries, err := os.ReadDir(ExportDir(ctx, s))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || !isArchiveName(e.Name()) {
			continue
		}
		out = append(out, Archive{Name: e.Name(), Bytes: info.Size(), CreatedAt: info.ModTime().UTC()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// OpenArchive opens one listed archive; any other name is refused.
func OpenArchive(ctx context.Context, s *store.Store, name string) (*os.File, error) {
	if !isArchiveName(name) {
		return nil, os.ErrNotExist
	}
	path := filepath.Join(ExportDir(ctx, s), name)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	return os.Open(path)
}
