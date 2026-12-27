// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/networkini/findiff/backend/internal/auth"
)

type userResponse struct {
	ID                 string `json:"id"`
	Username           string `json:"username"`
	MustChangePassword bool   `json:"must_change_password"`
	Role               string `json:"role"`
	TOTPEnabled        bool   `json:"totp_enabled"`
	CreatedAt          string `json:"created_at"`
}

// handleListUsers is admin-only (see the route group in router.go).
func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := make([]userResponse, len(users))
	for i, u := range users {
		resp[i] = userResponse{ID: u.ID, Username: u.Username, MustChangePassword: u.MustChangePassword, Role: u.Role, TOTPEnabled: u.TOTPEnabled, CreatedAt: u.CreatedAt.Format("2006-01-02T15:04:05Z07:00")}
	}
	writeJSON(w, http.StatusOK, resp)
}

type createUserRequest struct {
	Username     string `json:"username"`
	TempPassword string `json:"temp_password"`
	Role         string `json:"role"` // optional; defaults to the least-privileged "viewer"
}

// handleCreateUser creates a new account with a temporary password the
// inviter chooses and communicates out of band (there's no email/SMTP
// invite flow) — the new user is forced to set their own password on
// first login via must_change_password.
func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Username == "" || len(req.TempPassword) < 8 {
		writeError(w, http.StatusBadRequest, "username is required and temp_password must be at least 8 characters")
		return
	}

	if req.Role == "" {
		req.Role = auth.RoleViewer
	}
	if !auth.ValidRole(req.Role) {
		writeError(w, http.StatusBadRequest, "role must be one of viewer, editor, admin")
		return
	}

	existing, err := s.store.GetUserByUsername(r.Context(), req.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing != nil {
		writeError(w, http.StatusConflict, "a user with that username already exists")
		return
	}

	hash, err := auth.HashPassword(req.TempPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id, err := s.store.CreateUserWithTempPassword(r.Context(), req.Username, hash, req.Role)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

// bootstrapAdminUsername is the one account FinDiff creates itself, from
// FINDIFF_ADMIN_USERNAME/FINDIFF_ADMIN_PASSWORD on first run — see
// bootstrapAdminUser in cmd/findiff/main.go. It's permanently protected
// from deletion (regardless of how many other users exist) since it's the
// one account guaranteed to have operator-known, recoverable credentials;
// every other account only exists because someone invited it through the
// app itself.
const bootstrapAdminUsername = "admin"

// handleDeleteUser refuses to remove the "admin" account or the last
// remaining account — either would leave the instance with no reliable way
// to log back in, since there's no separate password-recovery flow.
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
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
	if target.Username == bootstrapAdminUsername {
		writeError(w, http.StatusBadRequest, "the admin account cannot be deleted")
		return
	}

	count, err := s.store.CountUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if count <= 1 {
		writeError(w, http.StatusBadRequest, "cannot delete the last remaining user")
		return
	}

	files, err := s.store.DeleteUser(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, a := range files {
		_ = s.ai.DeleteAttachmentFile(a) // best-effort; a missing file is not fatal
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type updateRoleRequest struct {
	Role string `json:"role"`
}

// handleUpdateUserRole changes another user's role. Three guards keep the
// instance administrable: you can't change your own role (no accidental
// self-demotion), the bootstrap "admin" account stays an admin, and the last
// remaining admin can't be demoted.
func (s *Server) handleUpdateUserRole(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, _ := auth.SessionFromContext(r.Context())

	var req updateRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !auth.ValidRole(req.Role) {
		writeError(w, http.StatusBadRequest, "role must be one of viewer, editor, admin")
		return
	}
	if id == sess.UserID {
		writeError(w, http.StatusBadRequest, "you cannot change your own role")
		return
	}

	target, err := s.store.GetUserByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if target.Username == bootstrapAdminUsername && req.Role != auth.RoleAdmin {
		writeError(w, http.StatusBadRequest, "the admin account must stay an admin")
		return
	}
	if target.Role == auth.RoleAdmin && req.Role != auth.RoleAdmin {
		admins, err := s.store.CountAdmins(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if admins <= 1 {
			writeError(w, http.StatusBadRequest, "cannot demote the last remaining admin")
			return
		}
	}

	if err := s.store.UpdateUserRole(r.Context(), id, req.Role); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.telemetry.Emit(r.Context(), "USER_ROLE_CHANGED", "auth", "INFO", nil, "role of user "+target.Username+" changed from "+target.Role+" to "+req.Role+" by "+sess.Username, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
