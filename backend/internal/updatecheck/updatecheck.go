// SPDX-License-Identifier: AGPL-3.0-only

// Package updatecheck tells an installation when a newer FinDiff has been released.
//
// It fetches one small public JSON file (the "manifest") a couple of times a day and compares
// versions. The request carries no identifier, no database information and no installation id:
// only a User-Agent naming this version. It can be turned off (FINDIFF_UPDATE_CHECK=false) for
// networks that must not call out, and then the app simply never mentions updates.
package updatecheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/networkini/findiff/backend/internal/version"
)

const (
	DefaultURL    = "https://findiff.fr/latest.json"
	checkInterval = 12 * time.Hour
	maxManifest   = 64 << 10
)

// Manifest is what the website publishes.
type Manifest struct {
	Version  string `json:"version"`
	Released string `json:"released"` // YYYY-MM-DD
	Notes    string `json:"notes"`
	URL      string `json:"url"` // where the release is described
}

// Status is what the app shows.
type Status struct {
	Enabled         bool          `json:"enabled"`
	Current         string        `json:"current"`
	Latest          string        `json:"latest"`
	UpdateAvailable bool          `json:"update_available"`
	Released        string        `json:"released,omitempty"`
	Notes           string        `json:"notes,omitempty"`
	URL             string        `json:"url,omitempty"`
	CheckedAt       *time.Time    `json:"checked_at"`
	Error           string        `json:"error,omitempty"`
	Build           version.Build `json:"build"`
}

type Checker struct {
	current string
	url     string
	enabled bool
	client  *http.Client

	mu   sync.Mutex
	last Status
}

func New(current, url string, enabled bool) *Checker {
	if url == "" {
		url = DefaultURL
	}
	return &Checker{
		current: current, url: url, enabled: enabled,
		client: &http.Client{Timeout: 10 * time.Second},
		last:   Status{Enabled: enabled, Current: current, Latest: current, Build: version.BuildInfo()},
	}
}

func (c *Checker) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// Run checks shortly after start and then twice a day until ctx ends. It never blocks startup.
func (c *Checker) Run(ctx context.Context) {
	if !c.enabled {
		return
	}
	select {
	case <-time.After(30 * time.Second):
	case <-ctx.Done():
		return
	}
	for {
		c.CheckNow(ctx)
		select {
		case <-time.After(checkInterval):
		case <-ctx.Done():
			return
		}
	}
}

// CheckNow fetches the manifest and updates the status. Failure keeps the previous answer and
// records the error: being offline must never look like "up to date" turning into "broken".
func (c *Checker) CheckNow(ctx context.Context) Status {
	if !c.enabled {
		return c.Status()
	}
	m, err := c.fetch(ctx)
	now := time.Now().UTC()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last.CheckedAt = &now
	if err != nil {
		c.last.Error = err.Error()
		return c.last
	}
	c.last.Error = ""
	c.last.Latest, c.last.Released, c.last.Notes, c.last.URL = m.Version, m.Released, m.Notes, m.URL
	c.last.UpdateAvailable = Compare(m.Version, c.current) > 0
	return c.last
}

func (c *Checker) fetch(ctx context.Context) (*Manifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "FinDiff/"+c.current)
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach the update server: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the update server answered %s", resp.Status)
	}
	var m Manifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxManifest)).Decode(&m); err != nil {
		return nil, fmt.Errorf("the update manifest is not valid JSON: %w", err)
	}
	if _, ok := parse(m.Version); !ok {
		return nil, fmt.Errorf("the update manifest has no usable version (%q)", m.Version)
	}
	// Only plain web links are shown to people; anything else (javascript:, data:) is dropped.
	if !strings.HasPrefix(m.URL, "https://") && !strings.HasPrefix(m.URL, "http://") {
		m.URL = ""
	}
	if len(m.Notes) > 1000 {
		m.Notes = m.Notes[:1000]
	}
	return &m, nil
}

// parse reads "1.2.3" or "v1.2.3" (a pre-release suffix after "-" is ignored).
func parse(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if v == "" || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Compare returns >0 when a is newer than b, <0 when older, 0 when equal or when either is not a
// release number (a "dev" build is never told to update).
func Compare(a, b string) int {
	pa, okA := parse(a)
	pb, okB := parse(b)
	if !okA || !okB {
		return 0
	}
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}
