// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/store"
)

const (
	totpIssuer         = "FinDiff"
	recoveryCodesCount = 8
)

func clientIP(r *http.Request) string {
	// RemoteAddr, never X-Forwarded-For: the header is client-controlled.
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return ip
	}
	return r.RemoteAddr
}

// finishLogin issues the session cookie. Both the plain login and the
// second-factor step end here so the cookie attributes can't diverge.
func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request, user *store.User) {
	token, err := s.auth.StartSession(user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   sessionCookieSecure(r),
	})
	s.telemetry.Emit(r.Context(), "AUTH_LOGIN", "auth", "INFO", nil, "user "+user.Username+" logged in", nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// verifySecondFactor checks either a TOTP code or a recovery code for a user.
// A TOTP step is accepted once only (replay-safe even across concurrent
// requests) and a recovery code is consumed on use.
func (s *Server) verifySecondFactor(ctx context.Context, userID, code, recovery string) (ok, usedRecovery bool, err error) {
	state, err := s.store.GetTOTPState(ctx, userID)
	if err != nil || state == nil || !state.Enabled {
		return false, false, err
	}

	if code != "" {
		secret, derr := s.box.Decrypt(state.SecretEncrypted)
		if derr != nil {
			return false, false, derr
		}
		step, valid := auth.VerifyTOTP(secret, code, time.Now(), state.LastStep)
		if !valid {
			return false, false, nil
		}
		advanced, aerr := s.store.AdvanceTOTPStep(ctx, userID, step)
		return advanced, false, aerr
	}

	if recovery != "" {
		norm := auth.NormalizeRecoveryCode(recovery)
		codes, lerr := s.store.ListUnusedRecoveryCodes(ctx, userID)
		if lerr != nil {
			return false, false, lerr
		}
		for _, c := range codes {
			if auth.VerifyHash(c.Hash, norm) {
				used, uerr := s.store.UseRecoveryCode(ctx, c.ID)
				return used, used, uerr
			}
		}
	}
	return false, false, nil
}

type login2FARequest struct {
	Challenge    string `json:"challenge"`
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

// handleLogin2FA completes a login that handleLogin parked behind a challenge.
func (s *Server) handleLogin2FA(w http.ResponseWriter, r *http.Request) {
	var req login2FARequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	// One guess at a time per sign-in, wherever it comes from: the 5-attempt budget
	// must hold for parallel requests too.
	defer s.limiter.Hold("challenge", req.Challenge)()
	userID, username, ok := s.challenges.Peek(req.Challenge)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]interface{}{"error": "sign-in expired, please start again", "restart": true})
		return
	}

	ip := clientIP(r)
	defer s.limiter.Hold(username, ip)()
	if allowed, wait := s.limiter.Allow(username, ip); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}

	valid, usedRecovery, err := s.verifySecondFactor(r.Context(), userID, req.Code, req.RecoveryCode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not verify code")
		return
	}
	if !valid {
		if lockout := s.limiter.RecordFailure(username, ip); lockout > 0 {
			s.telemetry.Emit(r.Context(), "AUTH_LOGIN_LOCKOUT", "auth", "ERROR", nil, "user "+username+" locked out from "+ip+" for "+lockout.String()+" after repeated failed second-factor attempts", nil)
		}
		s.telemetry.Emit(r.Context(), "AUTH_2FA_FAILED", "auth", "WARN", nil, "second-factor check failed for user "+username, nil)
		alive := s.challenges.Fail(req.Challenge)
		writeJSON(w, http.StatusUnauthorized, map[string]interface{}{"error": "invalid code", "restart": !alive})
		return
	}

	user, err := s.store.GetUserByID(r.Context(), userID)
	if err != nil || user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	s.challenges.Complete(req.Challenge)
	s.limiter.RecordSuccess(username, ip)
	if usedRecovery {
		left, _ := s.store.ListUnusedRecoveryCodes(r.Context(), userID)
		s.telemetry.Emit(r.Context(), "AUTH_RECOVERY_CODE_USED", "auth", "WARN", nil, "user "+username+" signed in with a recovery code ("+strconv.Itoa(len(left))+" left)", nil)
	}
	s.finishLogin(w, r, user)
}

// currentUser returns the user loadUser attached to the request.
func currentUser(r *http.Request) (*store.User, bool) {
	u, ok := r.Context().Value(currentUserKey{}).(*store.User)
	return u, ok
}

// handle2FASetup starts enrolment: it generates a secret, stores it as
// *pending* (login keeps ignoring it) and returns it for the authenticator app.
func (s *Server) handle2FASetup(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if user.TOTPEnabled {
		writeError(w, http.StatusConflict, "two-factor authentication is already enabled; disable it first to re-enrol")
		return
	}
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	enc, err := s.box.Encrypt(secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not protect secret")
		return
	}
	if err := s.store.SetTOTPPending(r.Context(), user.ID, enc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "uri": auth.TOTPURI(totpIssuer, user.Username, secret)})
}

type enable2FARequest struct {
	Code string `json:"code"`
}

// handle2FAEnable confirms enrolment: the user must produce a valid code from
// the pending secret, proving the app is set up correctly before it can lock
// them out. It returns the recovery codes — shown once, stored only as hashes.
func (s *Server) handle2FAEnable(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req enable2FARequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	ip := clientIP(r)
	defer s.limiter.Hold(user.Username, ip)()
	if allowed, wait := s.limiter.Allow(user.Username, ip); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}

	state, err := s.store.GetTOTPState(r.Context(), user.ID)
	if err != nil || state == nil {
		writeError(w, http.StatusInternalServerError, "could not read two-factor state")
		return
	}
	if state.Enabled {
		writeError(w, http.StatusConflict, "two-factor authentication is already enabled")
		return
	}
	if state.PendingEncrypted == "" {
		writeError(w, http.StatusBadRequest, "start setup first")
		return
	}
	secret, err := s.box.Decrypt(state.PendingEncrypted)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read pending secret")
		return
	}
	step, valid := auth.VerifyTOTP(secret, req.Code, time.Now(), 0)
	if !valid {
		s.limiter.RecordFailure(user.Username, ip)
		writeError(w, http.StatusBadRequest, "that code is not valid; check the time on your device and try the next code")
		return
	}

	codes, err := auth.NewRecoveryCodes(recoveryCodesCount)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	hashes := make([]string, len(codes))
	for i, c := range codes {
		if hashes[i], err = auth.HashPassword(c); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.store.EnableTOTP(r.Context(), user.ID, state.PendingEncrypted, step, hashes); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.limiter.RecordSuccess(user.Username, ip)
	s.telemetry.Emit(r.Context(), "AUTH_2FA_ENABLED", "auth", "INFO", nil, "user "+user.Username+" enabled two-factor authentication", nil)
	writeJSON(w, http.StatusOK, map[string]interface{}{"recovery_codes": codes})
}

type disable2FARequest struct {
	Password     string `json:"password"`
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

// handle2FADisable needs the password AND a current second factor, so a
// hijacked session alone cannot strip the account's protection.
func (s *Server) handle2FADisable(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req disable2FARequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !user.TOTPEnabled {
		writeError(w, http.StatusBadRequest, "two-factor authentication is not enabled")
		return
	}

	ip := clientIP(r)
	defer s.limiter.Hold(user.Username, ip)()
	if allowed, wait := s.limiter.Allow(user.Username, ip); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	if !auth.VerifyHash(user.PasswordHash, req.Password) {
		s.limiter.RecordFailure(user.Username, ip)
		writeError(w, http.StatusBadRequest, "password is incorrect")
		return
	}
	valid, _, err := s.verifySecondFactor(r.Context(), user.ID, req.Code, req.RecoveryCode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not verify code")
		return
	}
	if !valid {
		s.limiter.RecordFailure(user.Username, ip)
		writeError(w, http.StatusBadRequest, "that code is not valid")
		return
	}
	if err := s.store.DisableTOTP(r.Context(), user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.limiter.RecordSuccess(user.Username, ip)
	s.telemetry.Emit(r.Context(), "AUTH_2FA_DISABLED", "auth", "WARN", nil, "user "+user.Username+" disabled two-factor authentication", nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleAdminReset2FA lets an admin clear another user's 2FA when they have
// lost both their device and recovery codes. It is the only recovery path, so
// it is admin-only and (as a mutating call) lands in the audit log.
func (s *Server) handleAdminReset2FA(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	target, err := s.store.GetUserByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if err := s.store.DisableTOTP(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	actor := "an admin"
	if u, ok := currentUser(r); ok {
		actor = u.Username
	}
	s.telemetry.Emit(r.Context(), "AUTH_2FA_RESET", "auth", "WARN", nil, "two-factor authentication of "+target.Username+" was reset by "+actor, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
