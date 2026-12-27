// SPDX-License-Identifier: AGPL-3.0-only

package version

import (
	"runtime"
	"runtime/debug"
)

// Build says how this binary was made. People copy it from the About page into bug reports.
type Build struct {
	Go       string `json:"go"`
	Platform string `json:"platform"`
	Commit   string `json:"commit,omitempty"` // only known when Go built it inside a git checkout; not in the Docker image
}

// BuildInfo describes the running binary.
func BuildInfo() Build {
	b := Build{Go: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 7 {
				b.Commit = s.Value[:7]
			}
		}
	}
	return b
}
