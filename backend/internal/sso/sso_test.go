// SPDX-License-Identifier: AGPL-3.0-only

package sso

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

const (
	clientID     = "findiff"
	clientSecret = "s3cret"
	redirectURI  = "http://localhost:8080/api/auth/oidc/callback"
)

// mockIdP is a small but strict OpenID provider: it really checks the PKCE
// verifier and the client secret, and signs ID tokens with RS256.
type mockIdP struct {
	t      *testing.T
	srv    *httptest.Server
	key    *rsa.PrivateKey
	signer jose.Signer

	mu    sync.Mutex
	codes map[string]codeRec

	// per-test knobs
	claims        map[string]any
	audience      string
	issuerClaim   string
	nonceOverride *string
	expiresIn     time.Duration
	userinfo      map[string]any
}

type codeRec struct{ challenge, nonce, redirect string }

func newIdP(t *testing.T) *mockIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k1"}}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	m := &mockIdP{t: t, key: key, signer: signer, codes: map[string]codeRec{}, audience: clientID, expiresIn: time.Hour,
		claims: map[string]any{"email": "Alice@Example.com", "email_verified": true, "preferred_username": "alice", "name": "Alice", "groups": []string{"staff"}}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": m.srv.URL, "authorization_endpoint": m.srv.URL + "/authorize", "token_endpoint": m.srv.URL + "/token",
			"jwks_uri": m.srv.URL + "/jwks", "userinfo_endpoint": m.srv.URL + "/userinfo",
			"id_token_signing_alg_values_supported": []string{"RS256"}, "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if m.userinfo == nil {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(m.userinfo)
	})
	mux.HandleFunc("/token", m.token)
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockIdP) token(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	bad := func(code string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
	}
	if id != clientID || secret != clientSecret {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
		return
	}
	m.mu.Lock()
	rec, found := m.codes[r.Form.Get("code")]
	delete(m.codes, r.Form.Get("code")) // codes are single use
	m.mu.Unlock()
	if !found || r.Form.Get("redirect_uri") != rec.redirect {
		bad("invalid_grant")
		return
	}
	sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != rec.challenge {
		bad("invalid_grant") // PKCE: the verifier must hash to the challenge sent at authorize time
		return
	}
	nonce := rec.nonce
	if m.nonceOverride != nil {
		nonce = *m.nonceOverride
	}
	iss := m.srv.URL
	if m.issuerClaim != "" {
		iss = m.issuerClaim
	}
	std := jwt.Claims{Issuer: iss, Subject: "sub-123", Audience: jwt.Audience{m.audience}, IssuedAt: jwt.NewNumericDate(time.Now()), Expiry: jwt.NewNumericDate(time.Now().Add(m.expiresIn))}
	custom := map[string]any{"nonce": nonce}
	for k, v := range m.claims {
		custom[k] = v
	}
	raw, err := jwt.Signed(m.signer).Claims(std).Claims(custom).Serialize()
	if err != nil {
		m.t.Fatal(err)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": raw})
}

// authorize plays the browser + provider: it records what the authorize request
// asked for and returns the code and state the provider would redirect back with.
func (m *mockIdP) authorize(authURL string) (code, state string) {
	m.t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		m.t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != clientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" {
		m.t.Fatalf("authorize request is missing a required parameter: %v", q)
	}
	if !strings.Contains(q.Get("scope"), "openid") {
		m.t.Fatalf("scope %q lacks openid", q.Get("scope"))
	}
	b := make([]byte, 12)
	rand.Read(b)
	code = base64.RawURLEncoding.EncodeToString(b)
	m.mu.Lock()
	m.codes[code] = codeRec{challenge: q.Get("code_challenge"), nonce: q.Get("nonce"), redirect: q.Get("redirect_uri")}
	m.mu.Unlock()
	return code, q.Get("state")
}

type env struct {
	t    *testing.T
	idp  *mockIdP
	flow *Flow
	cfg  *Store
	st   *store.Store
	box  *crypto.Box
	ctx  context.Context
}

func newEnv(t *testing.T) *env {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	box, _ := crypto.New(base64.StdEncoding.EncodeToString(key))
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	idp := newIdP(t)
	cs := NewStore(st, box)
	e := &env{t: t, idp: idp, cfg: cs, st: st, box: box, flow: NewFlow(cs, box), ctx: context.Background()}
	e.save(Config{Enabled: true, Issuer: idp.srv.URL, ClientID: clientID, ClientSecret: clientSecret, DefaultRole: "viewer", AutoProvision: true})
	return e
}

func (e *env) save(c Config) {
	e.t.Helper()
	if c.ClientSecret == "" {
		c.ClientSecret = clientSecret
	}
	if err := e.cfg.Save(e.ctx, c); err != nil {
		e.t.Fatal(err)
	}
}

// signIn runs a complete, honest attempt.
func (e *env) signIn() (Identity, *Error) {
	e.t.Helper()
	authURL, cookie, err := e.flow.Begin(e.ctx, redirectURI)
	if err != nil {
		e.t.Fatalf("begin: %v", err)
	}
	code, state := e.idp.authorize(authURL)
	id, _, ferr := e.flow.Complete(e.ctx, redirectURI, cookie, code, state)
	return id, ferr
}

func wantCode(t *testing.T, err *Error, code string) {
	t.Helper()
	if err == nil || err.Code != code {
		t.Fatalf("got %v, want code %q", err, code)
	}
}

func TestHappyPath(t *testing.T) {
	e := newEnv(t)
	id, err := e.signIn()
	if err != nil {
		t.Fatal(err)
	}
	if id.Subject != "sub-123" || id.Email != "alice@example.com" || !id.EmailVerified || id.Username != "alice" || len(id.Groups) != 1 || id.Groups[0] != "staff" {
		t.Fatalf("identity %+v", id)
	}
}

func TestStateAndCookieProtections(t *testing.T) {
	e := newEnv(t)
	authURL, cookie, _ := e.flow.Begin(e.ctx, redirectURI)
	code, state := e.idp.authorize(authURL)

	_, _, err := e.flow.Complete(e.ctx, redirectURI, cookie, code, "attacker-chosen-state")
	wantCode(t, err, CodeState)
	_, _, err = e.flow.Complete(e.ctx, redirectURI, cookie, code, "")
	wantCode(t, err, CodeState)
	_, _, err = e.flow.Complete(e.ctx, redirectURI, "", code, state)
	wantCode(t, err, CodeState)
	_, _, err = e.flow.Complete(e.ctx, redirectURI, "garbage", code, state)
	wantCode(t, err, CodeState)
	// a cookie cannot be forged: flipping a byte breaks the authentication tag
	forged := []byte(cookie)
	forged[len(forged)/2] ^= 1
	_, _, err = e.flow.Complete(e.ctx, redirectURI, string(forged), code, state)
	wantCode(t, err, CodeState)

	// an expired attempt is refused even with the right state
	expired, _ := json.Marshal(attempt{State: state, Nonce: "n", Verifier: "v", Exp: time.Now().Add(-time.Second).Unix()})
	sealed, _ := e.box.Encrypt(string(expired))
	_, _, err = e.flow.Complete(e.ctx, redirectURI, sealed, code, state)
	wantCode(t, err, CodeState)

	// the legitimate completion still works once (the failures above did not burn the code)
	if _, _, err := e.flow.Complete(e.ctx, redirectURI, cookie, code, state); err != nil {
		t.Fatalf("honest completion failed: %v", err)
	}
	// and a code cannot be replayed
	_, _, err = e.flow.Complete(e.ctx, redirectURI, cookie, code, state)
	wantCode(t, err, CodeProvider)
}

func TestPKCEBindsTheCodeToTheBrowserThatStartedIt(t *testing.T) {
	e := newEnv(t)
	// attacker starts an attempt and gets a code for THEIR challenge...
	atkURL, _, _ := e.flow.Begin(e.ctx, redirectURI)
	atkCode, _ := e.idp.authorize(atkURL)
	// ...and the victim's browser (with its own cookie/verifier) is tricked into completing with it
	vicURL, vicCookie, _ := e.flow.Begin(e.ctx, redirectURI)
	_, vicState := e.idp.authorize(vicURL)
	_, _, err := e.flow.Complete(e.ctx, redirectURI, vicCookie, atkCode, vicState)
	wantCode(t, err, CodeProvider) // invalid_grant at the token endpoint: the verifier does not match
}

func TestIDTokenChecks(t *testing.T) {
	cases := map[string]func(m *mockIdP){
		"wrong audience": func(m *mockIdP) { m.audience = "someone-else" },
		"expired":        func(m *mockIdP) { m.expiresIn = -time.Minute },
		"wrong issuer":   func(m *mockIdP) { m.issuerClaim = "https://evil.example" },
		"nonce mismatch": func(m *mockIdP) { n := "replayed-nonce"; m.nonceOverride = &n },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			mutate(e.idp)
			_, err := e.signIn()
			wantCode(t, err, CodeToken)
		})
	}
}

func TestWrongClientSecretAndDisabled(t *testing.T) {
	e := newEnv(t)
	e.save(Config{Enabled: true, Issuer: e.idp.srv.URL, ClientID: clientID, ClientSecret: "wrong", DefaultRole: "viewer"})
	_, err := e.signIn()
	wantCode(t, err, CodeProvider)

	e.save(Config{Enabled: false, Issuer: e.idp.srv.URL, ClientID: clientID, ClientSecret: clientSecret, DefaultRole: "viewer"})
	_, _, berr := e.flow.Begin(e.ctx, redirectURI)
	wantCode(t, berr, CodeDisabled)
}

func TestUserInfoFillsGapsButNeverOverridesTheIDToken(t *testing.T) {
	e := newEnv(t)
	delete(e.idp.claims, "groups")
	e.idp.userinfo = map[string]any{"groups": []string{"from-userinfo"}, "email": "mallory@evil.example"}
	id, err := e.signIn()
	if err != nil {
		t.Fatal(err)
	}
	if id.Email != "alice@example.com" {
		t.Fatalf("userinfo overrode a signed claim: %q", id.Email)
	}
	if len(id.Groups) != 1 || id.Groups[0] != "from-userinfo" {
		t.Fatalf("groups from userinfo not used: %v", id.Groups)
	}
}

func TestIdentityFromClaims(t *testing.T) {
	id := IdentityFromClaims("s", map[string]any{"email": " Bob@X.COM ", "email_verified": "true", "roles": "a,b c"}, "roles")
	if id.Email != "bob@x.com" || !id.EmailVerified || len(id.Groups) != 3 {
		t.Fatalf("%+v", id)
	}
	if IdentityFromClaims("s", map[string]any{"email_verified": "yes"}, "").EmailVerified {
		t.Fatal(`only "true" counts as verified`)
	}
	if IdentityFromClaims("s", map[string]any{"email_verified": 1}, "").EmailVerified {
		t.Fatal("a number is not a verified flag")
	}
}

func TestDecide(t *testing.T) {
	base := Config{DefaultRole: "viewer"}
	ver := Identity{Email: "a@corp.com", EmailVerified: true, Groups: []string{"Staff"}}

	if r, err := Decide(base, ver); err != nil || r != "viewer" {
		t.Fatalf("default: %v %v", r, err)
	}
	// domain allow-list: verified and listed only
	dom := base
	dom.AllowedDomains = []string{"Corp.com"}
	if _, err := Decide(dom, ver); err != nil {
		t.Fatalf("allowed domain refused: %v", err)
	}
	for name, id := range map[string]Identity{
		"other domain": {Email: "a@other.com", EmailVerified: true},
		"unverified":   {Email: "a@corp.com", EmailVerified: false},
		"no email":     {},
		"suffix trick": {Email: "a@evilcorp.com", EmailVerified: true},
		"subdomain":    {Email: "a@sub.corp.com", EmailVerified: true},
	} {
		if _, err := Decide(dom, id); err == nil || err.Code != CodeDomain {
			t.Errorf("%s: %v", name, err)
		}
	}
	// group mapping: highest role wins, case-insensitive; unmapped follows DenyUnmapped
	m := Config{DefaultRole: "viewer", AdminGroups: []string{"admins"}, EditorGroups: []string{"staff"}, ViewerGroups: []string{"guests"}}
	if r, _ := Decide(m, Identity{Groups: []string{"guests", "STAFF"}}); r != "editor" {
		t.Fatalf("got %s", r)
	}
	if r, _ := Decide(m, Identity{Groups: []string{"guests", "staff", "Admins"}}); r != "admin" {
		t.Fatalf("got %s", r)
	}
	if r, err := Decide(m, Identity{Groups: []string{"unknown"}}); err != nil || r != "viewer" {
		t.Fatalf("unmapped should fall back to the default: %v %v", r, err)
	}
	m.DenyUnmapped = true
	if _, err := Decide(m, Identity{Groups: []string{"unknown"}}); err == nil || err.Code != CodeDenied {
		t.Fatalf("deny_unmapped: %v", err)
	}
}

func TestProvisioningRules(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	id := Identity{Subject: "sub-1", Email: "carol@example.com", EmailVerified: true}

	// a first sign-in creates an SSO-only account
	cfg := Config{AutoProvision: true, DefaultRole: "editor"}
	u, err := Provision(ctx, e.st, cfg, id, "editor")
	if err != nil || u.Role != "editor" || u.Username != "carol@example.com" || u.MustChangePassword {
		t.Fatalf("%+v %v", u, err)
	}
	if src, _ := e.st.GetUserAuthSource(ctx, u.ID); src != "oidc" {
		t.Fatalf("source %s", src)
	}
	// the account has no usable password
	for _, guess := range []string{"", "password", "carol@example.com"} {
		if tryPassword(u.PasswordHash, guess) {
			t.Fatalf("password %q works for an SSO account", guess)
		}
	}
	// the same subject again resolves to the same account
	again, err := Provision(ctx, e.st, cfg, id, "editor")
	if err != nil || again.ID != u.ID {
		t.Fatalf("second sign-in: %v %v", again, err)
	}
	// with group mapping the provider is the source of truth for the role
	mapped := Config{AutoProvision: true, DefaultRole: "viewer", AdminGroups: []string{"admins"}}
	promoted, _ := Provision(ctx, e.st, mapped, id, "admin")
	if promoted.Role != "admin" {
		t.Fatalf("role not synced: %s", promoted.Role)
	}
	// without mapping, a role an admin set locally is left alone
	plain := Config{AutoProvision: true, DefaultRole: "viewer"}
	kept, _ := Provision(ctx, e.st, plain, id, "viewer")
	if kept.Role != "admin" {
		t.Fatalf("an unmapped sign-in must not change the role, got %s", kept.Role)
	}

	// automatic creation off → refused
	if _, err := Provision(ctx, e.st, Config{}, Identity{Subject: "sub-2", Email: "dave@example.com", EmailVerified: true}, "viewer"); err == nil || err.Code != CodeNoAccount {
		t.Fatalf("no_account: %v", err)
	}
}

func TestNeverLinksOrClaimsAnExistingAccountByAccident(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	localID, _ := e.st.CreateUser(ctx, "boss@example.com", "hash")
	victim := Identity{Subject: "attacker-sub", Email: "boss@example.com", EmailVerified: true}

	// linking is off by default: a matching verified email must NOT take over the local admin
	if _, err := Provision(ctx, e.st, Config{AutoProvision: true, DefaultRole: "viewer"}, victim, "viewer"); err == nil || err.Code != CodeConflict {
		t.Fatalf("expected conflict, got %v", err)
	}
	// even with linking on, an UNVERIFIED email never links
	unverified := victim
	unverified.EmailVerified = false
	if _, err := Provision(ctx, e.st, Config{AutoProvision: true, LinkByVerifiedEmail: true, DefaultRole: "viewer"}, unverified, "viewer"); err == nil {
		t.Fatal("an unverified email linked an existing account")
	}
	if u, _ := e.st.GetUserByExternalID(ctx, "oidc", "attacker-sub"); u != nil {
		t.Fatal("the attacker identity was attached")
	}
	// with linking on and a verified email it links, once
	linked, err := Provision(ctx, e.st, Config{LinkByVerifiedEmail: true, DefaultRole: "viewer"}, victim, "viewer")
	if err != nil || linked.ID != localID {
		t.Fatalf("link: %v %v", linked, err)
	}
	// a second, different identity with the same email cannot steal the already-linked account
	other := Identity{Subject: "someone-else", Email: "boss@example.com", EmailVerified: true}
	if _, err := Provision(ctx, e.st, Config{LinkByVerifiedEmail: true, AutoProvision: true, DefaultRole: "viewer"}, other, "viewer"); err == nil || err.Code != CodeConflict {
		t.Fatalf("expected conflict for a second identity, got %v", err)
	}
}

func TestConfigValidationAndSecretHandling(t *testing.T) {
	e := newEnv(t)
	bad := map[string]Config{
		"no issuer":         {ClientID: "x", DefaultRole: "viewer"},
		"http remote":       {Issuer: "http://idp.example.com", ClientID: "x", DefaultRole: "viewer"},
		"not a url":         {Issuer: "idp", ClientID: "x", DefaultRole: "viewer"},
		"no client id":      {Issuer: "https://idp.example.com", DefaultRole: "viewer"},
		"bad role":          {Issuer: "https://idp.example.com", ClientID: "x", DefaultRole: "root"},
		"bad domain":        {Issuer: "https://idp.example.com", ClientID: "x", DefaultRole: "viewer", AllowedDomains: []string{"@corp.com"}},
		"enable, no secret": {Enabled: true, Issuer: "https://idp.example.com", ClientID: "x", DefaultRole: "viewer"},
	}
	// the env already stored a secret; use a fresh store for the "no secret" case
	fresh := NewStore(e.st, e.box)
	e.st.SetSetting(e.ctx, settingsKey, "")
	for name, c := range bad {
		if err := fresh.Save(e.ctx, c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := fresh.Save(e.ctx, Config{Issuer: "http://localhost:5556/dex", ClientID: "x", ClientSecret: "abc", DefaultRole: "viewer"}); err != nil {
		t.Fatalf("a local http issuer should be allowed: %v", err)
	}
	// the secret is stored encrypted, kept when left blank on a later save, and never returned
	raw, _, _ := e.st.GetSetting(e.ctx, settingsKey)
	if strings.Contains(raw, "abc") {
		t.Fatal("client secret stored in plain text")
	}
	if err := fresh.Save(e.ctx, Config{Issuer: "http://localhost:5556/dex", ClientID: "x2", DefaultRole: "viewer"}); err != nil {
		t.Fatal(err)
	}
	c, _ := fresh.Load(e.ctx)
	if sec, err := fresh.Secret(c); err != nil || sec != "abc" {
		t.Fatalf("secret not kept: %q %v", sec, err)
	}
	// ... but it belongs to that provider: another issuer needs its own
	if err := fresh.Save(e.ctx, Config{Issuer: "https://other.example.com", ClientID: "x2", DefaultRole: "viewer"}); err == nil {
		t.Error("the stored secret would be sent to another provider")
	}
	red := fresh.Redacted(c)
	b, _ := json.Marshal(red)
	if strings.Contains(string(b), "abc") || strings.Contains(string(b), "encrypted") || !red.HasSecret {
		t.Fatalf("redacted form leaks or lacks the flag: %s", b)
	}
}

func TestRedactedNeverSendsNullLists(t *testing.T) {
	// a fresh install has no lists saved; the UI joins them, so null would break the settings page
	out := (&Store{}).Redacted(Config{})
	for name, l := range map[string][]string{"scopes": out.Scopes, "allowed_domains": out.AllowedDomains, "admin_groups": out.AdminGroups, "editor_groups": out.EditorGroups, "viewer_groups": out.ViewerGroups} {
		if l == nil {
			t.Errorf("%s is nil; it must serialise as []", name)
		}
	}
}
