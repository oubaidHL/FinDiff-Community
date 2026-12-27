// SPDX-License-Identifier: AGPL-3.0-only

// Package webui embeds the built frontend (frontend/dist, copied here by
// `make build` / the Dockerfile as backend/internal/webui/dist) into the Go
// binary, so a production FinDiff deployment is a single executable with no
// separate static file server. See dist/index.html for the placeholder that
// ships until the real frontend build runs.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist
var distFS embed.FS

// Handler serves the embedded SPA, falling back to index.html for any path
// that isn't a real static asset (client-side routing).
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic("webui: dist not embedded: " + err.Error())
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(sub, cleanFSPath(r.URL.Path)); err != nil {
			r.URL.Path = "/"
		}
		fileServer.ServeHTTP(w, r)
	})
}

// cleanFSPath turns an HTTP request path into an fs.FS-valid path: no
// leading slash, and "." for the root (fs.Stat rejects "").
func cleanFSPath(p string) string {
	trimmed := p
	if len(trimmed) > 0 && trimmed[0] == '/' {
		trimmed = trimmed[1:]
	}
	if trimmed == "" {
		return "."
	}
	return trimmed
}
