// SPDX-License-Identifier: AGPL-3.0-only

// Package version holds the release this binary was built from. The Docker build stamps it
// from the VERSION file at the repository root; a plain `go build` reports "dev".
package version

// Version is set with -ldflags "-X github.com/networkini/findiff/backend/internal/version.Version=1.2.3".
var Version = "dev"
