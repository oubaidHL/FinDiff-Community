// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/sso"
)

func (s *Server) SetSSO(cfg *sso.Store, flow *sso.Flow) { s.ssoCfg, s.ssoFlow = cfg, flow }

func ssoRedirectURI(r *http.Request) string {
	return publicBaseURL(r) + "/api/auth/oidc/callback"
}

func secureCookie(r *http.Request) bool { return strings.HasPrefix(publicBaseURL(r), "https://") }

// handleSSOPublicConfig tells the login page whether to show the SSO button.
func (s *Server) handleSSOPublicConfig(w http.ResponseWriter, r *http.Request) {
	if s.ssoCfg == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	c, err := s.ssoCfg.Load(r.Context())
	if err != nil || !c.Enabled {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "label": c.ButtonLabel})
}

// ssoFailure sends the browser back to the login page with a fixed error code.
// The provider's own text is never shown (it could carry attacker-chosen markup);
// the detail goes to the server log instead.
func (s *Server) ssoFailure(w http.ResponseWriter, r *http.Request, e *sso.Error) {
	http.SetCookie(w, &http.Cookie{Name: sso.CookieName, Value: "", Path: "/api/auth/oidc", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookie(r)})
	detail := e.Code
	if e.Detail != nil {
		detail += ": " + e.Detail.Error()
	}
	s.telemetry.Emit(r.Context(), "AUTH_SSO_FAILED", "auth", "WARN", nil, "single sign-on failed ("+detail+")", nil)
	http.Redirect(w, r, "/login?sso_error="+url.QueryEscape(e.Code), http.StatusFound)
}

func (s *Server) handleSSOLogin(w http.ResponseWriter, r *http.Request) {
	if s.ssoFlow == nil {
		http.Redirect(w, r, "/login?sso_error=disabled", http.StatusFound)
		return
	}
	authURL, cookie, e := s.ssoFlow.Begin(r.Context(), ssoRedirectURI(r))
	if e != nil {
		s.ssoFailure(w, r, e)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sso.CookieName, Value: cookie, Path: "/api/auth/oidc", MaxAge: 600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookie(r)})
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleSSOCallback(w http.ResponseWriter, r *http.Request) {
	if s.ssoFlow == nil {
		http.Redirect(w, r, "/login?sso_error=disabled", http.StatusFound)
		return
	}
	q := r.URL.Query()
	if q.Get("error") != "" { // the user declined, or the provider refused
		s.ssoFailure(w, r, &sso.Error{Code: sso.CodeProvider, Detail: errString("provider returned error " + q.Get("error"))})
		return
	}
	cookie, _ := r.Cookie(sso.CookieName)
	val := ""
	if cookie != nil {
		val = cookie.Value
	}
	id, cfg, e := s.ssoFlow.Complete(r.Context(), ssoRedirectURI(r), val, q.Get("code"), q.Get("state"))
	if e != nil {
		s.ssoFailure(w, r, e)
		return
	}
	role, e := sso.Decide(cfg, id)
	if e != nil {
		s.ssoFailure(w, r, e)
		return
	}
	user, e := sso.Provision(r.Context(), s.store, cfg, id, role)
	if e != nil {
		s.ssoFailure(w, r, e)
		return
	}
	token, err := s.auth.StartSession(user)
	if err != nil {
		s.ssoFailure(w, r, &sso.Error{Code: sso.CodeProvider, Detail: err})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sso.CookieName, Value: "", Path: "/api/auth/oidc", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookie(r)})
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureCookie(r)})
	s.telemetry.Emit(r.Context(), "AUTH_SSO_LOGIN", "auth", "INFO", nil, "user "+user.Username+" signed in through single sign-on", nil)
	http.Redirect(w, r, "/", http.StatusFound)
}

type errString string

func (e errString) Error() string { return string(e) }

// ---- admin settings --------------------------------------------------------------------

func (s *Server) handleGetSSOSettings(w http.ResponseWriter, r *http.Request) {
	c, err := s.ssoCfg.Load(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]any{"config": s.ssoCfg.Redacted(c), "redirect_uri": ssoRedirectURI(r)}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutSSOSettings(w http.ResponseWriter, r *http.Request) {
	var c sso.Config
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.ssoCfg.Save(r.Context(), c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleTestSSOSettings checks that the issuer answers with a valid discovery document.
func (s *Server) handleTestSSOSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Issuer string `json:"issuer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Issuer == "" {
		writeError(w, http.StatusBadRequest, "issuer is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(ctx, req.Issuer)
	if err != nil {
		writeError(w, http.StatusBadGateway, "discovery failed: "+err.Error())
		return
	}
	var doc struct {
		Auth  string `json:"authorization_endpoint"`
		Token string `json:"token_endpoint"`
	}
	_ = p.Claims(&doc)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "authorization_endpoint": doc.Auth, "token_endpoint": doc.Token})
}
