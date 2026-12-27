// SPDX-License-Identifier: AGPL-3.0-only

// Package sso implements OpenID Connect sign-in (Authorization Code flow with
// PKCE) against any standards-compliant identity provider.
package sso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

const settingsKey = "oidc_config"

type Config struct {
	Enabled      bool   `json:"enabled"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"` // plaintext only in requests; never stored or returned
	// ClientSecretEncrypted is what is stored.
	ClientSecretEncrypted string   `json:"client_secret_encrypted,omitempty"`
	HasSecret             bool     `json:"has_secret,omitempty"` // response-only
	ButtonLabel           string   `json:"button_label"`
	Scopes                []string `json:"scopes"`          // "openid" is always requested; add e.g. "groups" for group mapping
	AllowedDomains        []string `json:"allowed_domains"` // verified-email domains allowed to sign in; empty = any
	AutoProvision         bool     `json:"auto_provision"`  // create an account on first sign-in
	DefaultRole           string   `json:"default_role"`
	LinkByVerifiedEmail   bool     `json:"link_by_verified_email"` // attach to an existing local account with the same verified email
	GroupsClaim           string   `json:"groups_claim"`
	AdminGroups           []string `json:"admin_groups"`
	EditorGroups          []string `json:"editor_groups"`
	ViewerGroups          []string `json:"viewer_groups"`
	DenyUnmapped          bool     `json:"deny_unmapped"` // with group mapping: refuse users in none of the groups
}

func (c Config) Mapped() bool {
	return len(c.AdminGroups)+len(c.EditorGroups)+len(c.ViewerGroups) > 0
}

// Validate checks a configuration that is about to be saved.
func (c Config) Validate() error {
	if c.Issuer == "" {
		return errors.New("issuer URL is required")
	}
	u, err := url.Parse(c.Issuer)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("issuer must be an http(s) URL")
	}
	if u.Scheme == "http" && !isLocalHost(u.Hostname()) {
		return errors.New("a non-local issuer must use https")
	}
	if strings.TrimSpace(c.ClientID) == "" {
		return errors.New("client ID is required")
	}
	if !auth.ValidRole(c.DefaultRole) {
		return errors.New("default role must be viewer, editor or admin")
	}
	for _, d := range c.AllowedDomains {
		if strings.TrimSpace(d) == "" || strings.ContainsAny(d, "@ /") {
			return fmt.Errorf("%q is not a valid domain (use example.com)", d)
		}
	}
	return nil
}

func isLocalHost(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }

// Store reads and writes the configuration, keeping the client secret encrypted.
type Store struct {
	st  *store.Store
	box *crypto.Box
}

func NewStore(st *store.Store, box *crypto.Box) *Store { return &Store{st: st, box: box} }

func (s *Store) Load(ctx context.Context) (Config, error) {
	raw, ok, err := s.st.GetSetting(ctx, settingsKey)
	if err != nil || !ok || raw == "" {
		return Config{DefaultRole: auth.RoleViewer, GroupsClaim: "groups", ButtonLabel: "Single sign-on", Scopes: []string{"openid", "email", "profile"}}, err
	}
	var c Config
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return Config{}, fmt.Errorf("parsing sso configuration: %w", err)
	}
	return c, nil
}

// Save validates and stores. An empty ClientSecret keeps the stored one.
func (s *Store) Save(ctx context.Context, c Config) error {
	if c.GroupsClaim == "" {
		c.GroupsClaim = "groups"
	}
	if c.ButtonLabel == "" {
		c.ButtonLabel = "Single sign-on"
	}
	if c.DefaultRole == "" {
		c.DefaultRole = auth.RoleViewer
	}
	if len(c.Scopes) == 0 {
		c.Scopes = []string{"openid", "email", "profile"}
	}
	if err := c.Validate(); err != nil {
		return err
	}
	prev, err := s.Load(ctx)
	if err != nil {
		return err
	}
	switch {
	case c.ClientSecret != "":
		enc, err := s.box.Encrypt(c.ClientSecret)
		if err != nil {
			return err
		}
		c.ClientSecretEncrypted = enc
	case prev.ClientSecretEncrypted != "" && prev.Issuer != "" && c.Issuer != prev.Issuer:
		return errors.New("the issuer changed: enter the client secret again")
	default:
		c.ClientSecretEncrypted = prev.ClientSecretEncrypted
	}
	if c.Enabled && c.ClientSecretEncrypted == "" {
		return errors.New("a client secret is required to enable sign-in")
	}
	c.ClientSecret, c.HasSecret = "", false
	b, _ := json.Marshal(c)
	return s.st.SetSetting(ctx, settingsKey, string(b))
}

// Redacted is the form returned to the admin UI: no secret, only whether one is set.
func (s *Store) Redacted(c Config) Config {
	c.HasSecret = c.ClientSecretEncrypted != ""
	c.ClientSecret, c.ClientSecretEncrypted = "", ""
	// Lists that were never set must reach the UI as [], not null.
	for _, l := range []*[]string{&c.Scopes, &c.AllowedDomains, &c.AdminGroups, &c.EditorGroups, &c.ViewerGroups} {
		if *l == nil {
			*l = []string{}
		}
	}
	return c
}

// Secret decrypts the stored client secret.
func (s *Store) Secret(c Config) (string, error) {
	return s.box.Decrypt(c.ClientSecretEncrypted)
}
