// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/store"
)

// maxUsername is far above any real name (sign-in names may be email addresses).
const maxUsername = 320

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if len(req.Username) > maxUsername {
		// No account has such a name; do not write it to the event log.
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}

	ip := clientIP(r)
	defer s.limiter.Hold(req.Username, ip)()
	if ok, wait := s.limiter.Allow(req.Username, ip); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many failed login attempts, try again later")
		return
	}

	user, err := s.auth.CheckPassword(r.Context(), req.Username, req.Password)
	if err != nil {
		if lockout := s.limiter.RecordFailure(req.Username, ip); lockout > 0 {
			s.telemetry.Emit(r.Context(), "AUTH_LOGIN_LOCKOUT", "auth", "ERROR", nil, "user "+req.Username+" locked out from "+ip+" for "+lockout.String()+" after repeated failed logins", nil)
		}
		s.telemetry.Emit(r.Context(), "AUTH_LOGIN_FAILED", "auth", "WARN", nil, "login attempt failed for user "+req.Username, nil)
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}

	if user.TOTPEnabled {
		// Password is right but the login is not finished: hand out a short-lived
		// challenge, NOT a session. The failure counter is deliberately not reset
		// here, so guessing second-factor codes keeps counting toward a lockout.
		tok, err := s.challenges.Create(user.ID, user.Username)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not start sign-in")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "totp_required", "challenge": tok})
		return
	}

	s.limiter.RecordSuccess(req.Username, ip)
	s.finishLogin(w, r, user)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
		s.auth.Logout(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: sessionCookieSecure(r)})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type currentUserResponse struct {
	Username           string `json:"username"`
	MustChangePassword bool   `json:"must_change_password"`
	Role               string `json:"role"`
	TOTPEnabled        bool   `json:"totp_enabled"`
	RecoveryCodesLeft  int    `json:"recovery_codes_left"`
}

// handleMe re-reads the user row (not just the session) on every call so
// must_change_password is always current — right after a successful
// password change, the very next /me call reflects it without requiring
// a fresh login.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(auth.SessionCookieName)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	sess, ok := s.auth.ValidateToken(cookie.Value)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	user, err := s.store.GetUserByID(r.Context(), sess.UserID)
	if err != nil || user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	writeJSON(w, http.StatusOK, currentUserResponse{Username: user.Username, MustChangePassword: user.MustChangePassword, Role: user.Role, TOTPEnabled: user.TOTPEnabled, RecoveryCodesLeft: s.recoveryCodesLeft(r.Context(), user)})
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	sess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req changePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Guessing the current password from a stolen session counts like guessing at sign-in.
	ip := clientIP(r)
	defer s.limiter.Hold(sess.Username, ip)()
	if allowed, wait := s.limiter.Allow(sess.Username, ip); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	if err := s.auth.ChangePassword(r.Context(), sess.UserID, req.CurrentPassword, req.NewPassword); err != nil {
		if errors.Is(err, auth.ErrWrongPassword) {
			s.limiter.RecordFailure(sess.Username, ip)
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.limiter.RecordSuccess(sess.Username, ip)
	// Whoever else is signed in with the old password is signed out.
	keep := ""
	if c, err := r.Cookie(auth.SessionCookieName); err == nil {
		keep = c.Value
	}
	s.auth.EndOtherSessions(sess.UserID, keep)

	s.telemetry.Emit(r.Context(), "AUTH_PASSWORD_CHANGED", "auth", "INFO", nil, "user "+sess.Username+" changed their password", nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) recoveryCodesLeft(ctx context.Context, u *store.User) int {
	if !u.TOTPEnabled {
		return 0
	}
	codes, err := s.store.ListUnusedRecoveryCodes(ctx, u.ID)
	if err != nil {
		return 0
	}
	return len(codes)
}
