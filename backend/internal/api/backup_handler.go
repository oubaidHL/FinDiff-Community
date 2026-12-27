// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/networkini/findiff/backend/internal/auth"
)

// handleDownloadBackup streams a consistent copy of FinDiff's local store.
// Admin-only: the file holds password hashes and encrypted connection strings.
// It is a GET, so the audit middleware (mutations only) wouldn't see it;
// the download is recorded to System Health explicitly instead.
func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	dir, err := os.MkdirTemp("", "findiff-backup-")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not prepare backup")
		return
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, "findiff.db")
	if err := s.store.BackupTo(r.Context(), path); err != nil {
		s.telemetry.Emit(r.Context(), "BACKUP_FAILED", "api", "ERROR", nil, err.Error(), nil)
		writeError(w, http.StatusInternalServerError, "backup failed: "+err.Error())
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read backup")
		return
	}
	defer f.Close()

	who := "unknown"
	if sess, ok := auth.SessionFromContext(r.Context()); ok {
		who = sess.Username
	}
	s.telemetry.Emit(r.Context(), "BACKUP_DOWNLOADED", "api", "INFO", nil, "database backup downloaded by "+who, nil)

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="findiff-backup-%s.db"`, time.Now().UTC().Format("20060102-150405")))
	w.Header().Set("Cache-Control", "no-store")
	if fi, err := f.Stat(); err == nil {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", fi.Size()))
	}
	_, _ = io.Copy(w, f)
}
