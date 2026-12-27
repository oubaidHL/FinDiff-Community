// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/store"
)

type currentUserKey struct{}

// passwordChangeAllowed are the only routes a user flagged
// must_change_password may call: enough to see who they are, change the
// password, or sign out.
var passwordChangeAllowed = map[string]bool{
	"/api/auth/me":              true,
	"/api/auth/logout":          true,
	"/api/auth/change-password": true,
}

// loadUser runs after auth.Middleware. It loads the caller's current user row
// once per request (so role changes, deletions and the forced-password-change
// flag take effect immediately instead of when the session expires), enforces
// must_change_password on the server, and stashes the user for requireRole.
func (s *Server) loadUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := auth.SessionFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		user, err := s.store.GetUserByID(r.Context(), sess.UserID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not verify permissions")
			return
		}
		if user == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if user.MustChangePassword && !passwordChangeAllowed[r.URL.Path] {
			writeError(w, http.StatusForbidden, "you must change your temporary password before using FinDiff")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), currentUserKey{}, user)))
	})
}

// requireRole gates a route group on the caller's role. Mount it after
// loadUser, which supplies the user.
func (s *Server) requireRole(min string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := r.Context().Value(currentUserKey{}).(*store.User)
			if !ok {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			if !auth.RoleAtLeast(user.Role, min) {
				writeError(w, http.StatusForbidden, "your role ("+user.Role+") does not allow this action; "+min+" required")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
