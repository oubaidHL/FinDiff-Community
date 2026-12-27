// SPDX-License-Identifier: AGPL-3.0-only

package sso

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

const (
	CookieName = "findiff_sso"
	cookieTTL  = 10 * time.Minute
)

// Error carries a short, fixed code that is safe to show in the browser (the
// provider's own text never is) plus the detail kept for the server log.
type Error struct {
	Code   string
	Detail error
}

func (e *Error) Error() string {
	if e.Detail != nil {
		return e.Code + ": " + e.Detail.Error()
	}
	return e.Code
}
func (e *Error) Unwrap() error { return e.Detail }

func fail(code string, detail error) *Error { return &Error{Code: code, Detail: detail} }

// Codes surfaced to the login page.
const (
	CodeDisabled  = "disabled"   // SSO is not enabled
	CodeProvider  = "provider"   // the identity provider could not be reached or misbehaved
	CodeState     = "state"      // the sign-in attempt expired or did not match this browser
	CodeToken     = "token"      // the identity token was not valid
	CodeDomain    = "domain"     // the email's domain is not allowed
	CodeDenied    = "denied"     // not in any permitted group
	CodeNoAccount = "no_account" // no account and automatic creation is off
	CodeConflict  = "conflict"   // a different account already uses that name
)

type Identity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Username      string // preferred_username
	Name          string
	Groups        []string
}

type attempt struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Exp      int64  `json:"e"`
}

type Flow struct {
	cfg    *Store
	box    *crypto.Box
	client *http.Client

	mu       sync.Mutex
	provider *oidc.Provider
	issuer   string
	fetched  time.Time
}

func NewFlow(cfg *Store, box *crypto.Box) *Flow {
	return &Flow{cfg: cfg, box: box, client: &http.Client{Timeout: 15 * time.Second}}
}

func (f *Flow) ctx(ctx context.Context) context.Context { return oidc.ClientContext(ctx, f.client) }

func (f *Flow) getProvider(ctx context.Context, issuer string) (*oidc.Provider, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.provider != nil && f.issuer == issuer && time.Since(f.fetched) < 10*time.Minute {
		return f.provider, nil
	}
	p, err := oidc.NewProvider(f.ctx(ctx), issuer)
	if err != nil {
		return nil, err
	}
	f.provider, f.issuer, f.fetched = p, issuer, time.Now()
	return p, nil
}

func random(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (f *Flow) oauthConfig(c Config, p *oidc.Provider, redirectURI string) (*oauth2.Config, error) {
	secret, err := f.cfg.Secret(c)
	if err != nil {
		return nil, fmt.Errorf("reading client secret: %w", err)
	}
	scopes := c.Scopes
	hasOpenID := false
	for _, s := range scopes {
		if s == oidc.ScopeOpenID {
			hasOpenID = true
		}
	}
	if !hasOpenID {
		scopes = append([]string{oidc.ScopeOpenID}, scopes...)
	}
	return &oauth2.Config{ClientID: c.ClientID, ClientSecret: secret, Endpoint: p.Endpoint(), RedirectURL: redirectURI, Scopes: scopes}, nil
}

// Begin starts a sign-in: it returns the provider URL to send the browser to and the
// value for the short-lived cookie that binds the attempt to this browser. The cookie
// is encrypted and authenticated (AES-GCM under the master key), so its contents
// (state, nonce, PKCE verifier) can be neither read nor forged by the client.
func (f *Flow) Begin(ctx context.Context, redirectURI string) (string, string, *Error) {
	c, err := f.cfg.Load(ctx)
	if err != nil {
		return "", "", fail(CodeProvider, err)
	}
	if !c.Enabled {
		return "", "", fail(CodeDisabled, nil)
	}
	p, err := f.getProvider(ctx, c.Issuer)
	if err != nil {
		return "", "", fail(CodeProvider, err)
	}
	oc, err := f.oauthConfig(c, p, redirectURI)
	if err != nil {
		return "", "", fail(CodeProvider, err)
	}
	state, err1 := random(24)
	nonce, err2 := random(24)
	verifier := oauth2.GenerateVerifier()
	if err1 != nil || err2 != nil {
		return "", "", fail(CodeProvider, errors.New("random source failed"))
	}
	payload, _ := json.Marshal(attempt{State: state, Nonce: nonce, Verifier: verifier, Exp: time.Now().Add(cookieTTL).Unix()})
	sealed, err := f.box.Encrypt(string(payload))
	if err != nil {
		return "", "", fail(CodeProvider, err)
	}
	url := oc.AuthCodeURL(state, oauth2.SetAuthURLParam("nonce", nonce), oauth2.S256ChallengeOption(verifier))
	return url, sealed, nil
}

// Complete finishes a sign-in from the provider's redirect.
func (f *Flow) Complete(ctx context.Context, redirectURI, cookieValue, code, state string) (Identity, Config, *Error) {
	c, err := f.cfg.Load(ctx)
	if err != nil {
		return Identity{}, c, fail(CodeProvider, err)
	}
	if !c.Enabled {
		return Identity{}, c, fail(CodeDisabled, nil)
	}
	plain, err := f.box.Decrypt(cookieValue)
	if err != nil {
		return Identity{}, c, fail(CodeState, errors.New("sign-in cookie missing or not valid"))
	}
	var at attempt
	if json.Unmarshal([]byte(plain), &at) != nil || time.Now().Unix() > at.Exp {
		return Identity{}, c, fail(CodeState, errors.New("sign-in attempt expired"))
	}
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(at.State)) != 1 {
		return Identity{}, c, fail(CodeState, errors.New("state mismatch"))
	}
	if code == "" {
		return Identity{}, c, fail(CodeProvider, errors.New("no authorization code"))
	}

	p, err := f.getProvider(ctx, c.Issuer)
	if err != nil {
		return Identity{}, c, fail(CodeProvider, err)
	}
	oc, err := f.oauthConfig(c, p, redirectURI)
	if err != nil {
		return Identity{}, c, fail(CodeProvider, err)
	}
	tok, err := oc.Exchange(f.ctx(ctx), code, oauth2.VerifierOption(at.Verifier))
	if err != nil {
		return Identity{}, c, fail(CodeProvider, fmt.Errorf("code exchange: %w", err))
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return Identity{}, c, fail(CodeToken, errors.New("the provider returned no ID token"))
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: c.ClientID}).Verify(f.ctx(ctx), raw)
	if err != nil {
		return Identity{}, c, fail(CodeToken, err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(at.Nonce)) != 1 {
		return Identity{}, c, fail(CodeToken, errors.New("nonce mismatch"))
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		return Identity{}, c, fail(CodeToken, err)
	}
	// Some providers put profile data only in /userinfo; merge it without letting it override the ID token.
	if ui, err := p.UserInfo(f.ctx(ctx), oc.TokenSource(f.ctx(ctx), tok)); err == nil {
		var extra map[string]any
		if ui.Claims(&extra) == nil {
			for k, v := range extra {
				if _, ok := claims[k]; !ok {
					claims[k] = v
				}
			}
		}
	}
	return IdentityFromClaims(idt.Subject, claims, c.GroupsClaim), c, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// IdentityFromClaims normalises provider claims; email_verified arrives as a bool at most
// providers and as the string "true" at some (Azure AD, Cognito).
func IdentityFromClaims(sub string, claims map[string]any, groupsClaim string) Identity {
	id := Identity{Subject: sub, Email: strings.ToLower(strings.TrimSpace(str(claims["email"]))), Username: str(claims["preferred_username"]), Name: str(claims["name"])}
	switch v := claims["email_verified"].(type) {
	case bool:
		id.EmailVerified = v
	case string:
		id.EmailVerified = strings.EqualFold(v, "true")
	}
	if groupsClaim == "" {
		groupsClaim = "groups"
	}
	switch g := claims[groupsClaim].(type) {
	case []any:
		for _, x := range g {
			if s, ok := x.(string); ok {
				id.Groups = append(id.Groups, s)
			}
		}
	case string: // a single group, or a delimited list some providers emit
		for _, s := range strings.FieldsFunc(g, func(r rune) bool { return r == ',' || r == ' ' }) {
			id.Groups = append(id.Groups, s)
		}
	}
	return id
}

func has(list []string, group string) bool {
	for _, g := range list {
		if strings.EqualFold(g, group) {
			return true
		}
	}
	return false
}

// Decide applies the policy that needs no database: the verified-email domain
// allow-list and the group-to-role mapping. The highest matching role wins.
func Decide(c Config, id Identity) (string, *Error) {
	if len(c.AllowedDomains) > 0 {
		at := strings.LastIndex(id.Email, "@")
		if !id.EmailVerified || at < 0 {
			return "", fail(CodeDomain, errors.New("no verified email address"))
		}
		allowed := false
		for _, d := range c.AllowedDomains {
			if strings.EqualFold(strings.TrimSpace(d), id.Email[at+1:]) {
				allowed = true
			}
		}
		if !allowed {
			return "", fail(CodeDomain, fmt.Errorf("domain %s is not allowed", id.Email[at+1:]))
		}
	}
	if !c.Mapped() {
		return c.DefaultRole, nil
	}
	best := ""
	rank := map[string]int{auth.RoleViewer: 1, auth.RoleEditor: 2, auth.RoleAdmin: 3}
	for _, g := range id.Groups {
		for role, list := range map[string][]string{auth.RoleAdmin: c.AdminGroups, auth.RoleEditor: c.EditorGroups, auth.RoleViewer: c.ViewerGroups} {
			if has(list, g) && rank[role] > rank[best] {
				best = role
			}
		}
	}
	if best == "" {
		if c.DenyUnmapped {
			return "", fail(CodeDenied, errors.New("not a member of any permitted group"))
		}
		return c.DefaultRole, nil
	}
	return best, nil
}

// Provision finds or creates the account for an identity. It never links to an
// existing account by a bare (unverified) email, which would let anyone who can
// register that address at the provider take the account over.
func Provision(ctx context.Context, st *store.Store, c Config, id Identity, role string) (*store.User, *Error) {
	if id.Subject == "" {
		return nil, fail(CodeToken, errors.New("the ID token has no subject"))
	}
	syncRole := func(u *store.User) *store.User {
		if c.Mapped() && u.Role != role {
			if err := st.UpdateUserRole(ctx, u.ID, role); err == nil {
				u.Role = role
			}
		}
		return u
	}

	if u, err := st.GetUserByExternalID(ctx, store.AuthSourceOIDC, id.Subject); err != nil {
		return nil, fail(CodeProvider, err)
	} else if u != nil {
		return syncRole(u), nil
	}

	if c.LinkByVerifiedEmail && id.EmailVerified && id.Email != "" {
		u, err := st.GetUserByUsername(ctx, id.Email)
		if err != nil {
			return nil, fail(CodeProvider, err)
		}
		if u != nil {
			src, _ := st.GetUserAuthSource(ctx, u.ID)
			if src != "local" {
				return nil, fail(CodeConflict, errors.New("that account is already tied to another identity"))
			}
			if err := st.LinkUserToSSO(ctx, u.ID, store.AuthSourceOIDC, id.Subject); err != nil {
				return nil, fail(CodeConflict, err)
			}
			return syncRole(u), nil
		}
	}

	if !c.AutoProvision {
		return nil, fail(CodeNoAccount, errors.New("no account is tied to this identity and automatic creation is off"))
	}
	username := id.Email
	if username == "" {
		username = strings.ToLower(id.Username)
	}
	if username == "" {
		username = "oidc-" + id.Subject
	}
	if existing, err := st.GetUserByUsername(ctx, username); err != nil {
		return nil, fail(CodeProvider, err)
	} else if existing != nil {
		return nil, fail(CodeConflict, fmt.Errorf("an account named %q already exists", username))
	}
	junk, _ := random(32)
	hash, err := bcrypt.GenerateFromPassword([]byte(junk), bcrypt.MinCost)
	if err != nil {
		return nil, fail(CodeProvider, err)
	}
	uid, err := st.CreateSSOUser(ctx, username, string(hash), role, store.AuthSourceOIDC, id.Subject)
	if err != nil {
		return nil, fail(CodeConflict, err)
	}
	u, err := st.GetUserByID(ctx, uid)
	if err != nil || u == nil {
		return nil, fail(CodeProvider, errors.New("could not load the new account"))
	}
	return u, nil
}

var _ = auth.RoleAdmin
