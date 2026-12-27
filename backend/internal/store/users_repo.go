// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type User struct {
	ID                 string
	Username           string
	PasswordHash       string
	MustChangePassword bool
	Role               string // viewer, editor or admin
	TOTPEnabled        bool
	CreatedAt          time.Time
}

// CreateUser leaves must_change_password at its default (false) — used for
// the env-var-bootstrapped first admin, who already knows their own
// password. Use CreateUserWithTempPassword for anyone invited afterward.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash string) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, username, password_hash, role) VALUES (?, ?, ?, 'admin')`,
		id, username, passwordHash)
	if err != nil {
		return "", fmt.Errorf("creating user %s: %w", username, err)
	}
	return id, nil
}

// CreateUserWithTempPassword is how one logged-in user invites another —
// the new account is flagged must_change_password so the temporary
// password can't linger as their real one.
func (s *Store) CreateUserWithTempPassword(ctx context.Context, username, passwordHash, role string) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, username, password_hash, must_change_password, role) VALUES (?, ?, ?, 1, ?)`,
		id, username, passwordHash, role)
	if err != nil {
		return "", fmt.Errorf("creating user %s: %w", username, err)
	}
	return id, nil
}

func scanUser(row rowScanner) (*User, error) {
	var u User
	var mustChange, totp int
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &mustChange, &u.Role, &totp, &u.CreatedAt); err != nil {
		return nil, err
	}
	u.MustChangePassword = mustChange != 0
	u.TOTPEnabled = totp != 0
	return &u, nil
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, must_change_password, role, totp_enabled, created_at FROM users WHERE username = ?`, username)
	u, err := scanUser(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetching user %s: %w", username, err)
	}
	return u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (*User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, must_change_password, role, totp_enabled, created_at FROM users WHERE id = ?`, id)
	u, err := scanUser(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetching user %s: %w", id, err)
	}
	return u, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, username, password_hash, must_change_password, role, totp_enabled, created_at FROM users ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("listing users: %w", err)
	}
	defer rows.Close()

	result := make([]User, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning user: %w", err)
		}
		result = append(result, *u)
	}
	return result, rows.Err()
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting users: %w", err)
	}
	return n, nil
}

// UpdatePassword also clears must_change_password — the whole point of the
// flag is to force exactly one password change, not repeated ones.
func (s *Store) UpdatePassword(ctx context.Context, userID, passwordHash string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, must_change_password = 0 WHERE id = ?`, passwordHash, userID)
	if err != nil {
		return fmt.Errorf("updating password for user %s: %w", userID, err)
	}
	return nil
}

// DeleteUser removes an account together with its Copilot conversations, which
// are private to it. It returns the attachments that went with them, so the
// caller can delete their files.
func (s *Store) DeleteUser(ctx context.Context, id string) ([]AIAttachment, error) {
	var files []AIAttachment
	conversations, err := s.ListAIConversations(ctx, id, false)
	if err != nil {
		return nil, err
	}
	for _, c := range conversations {
		attachments, err := s.ListAIAttachments(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		files = append(files, attachments...)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("starting user delete transaction: %w", err)
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM ai_attachments WHERE conversation_id IN (SELECT id FROM ai_conversations WHERE user_id = ?)`,
		`DELETE FROM ai_messages WHERE conversation_id IN (SELECT id FROM ai_conversations WHERE user_id = ?)`,
		`DELETE FROM ai_conversations WHERE user_id = ?`,
		`DELETE FROM users WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return nil, fmt.Errorf("deleting user %s: %w", id, err)
		}
	}
	return files, tx.Commit()
}

func (s *Store) UpdateUserRole(ctx context.Context, id, role string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET role = ? WHERE id = ?`, role, id)
	if err != nil {
		return fmt.Errorf("updating role for user %s: %w", id, err)
	}
	return nil
}

func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting admins: %w", err)
	}
	return n, nil
}

// ---- single sign-on ---------------------------------------------------------

const AuthSourceOIDC = "oidc"

// GetUserByExternalID finds the account tied to an identity-provider subject.
func (s *Store) GetUserByExternalID(ctx context.Context, source, externalID string) (*User, error) {
	if externalID == "" {
		return nil, nil
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE auth_source = ? AND external_id = ?`, source, externalID).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(ctx, id)
}

// CreateSSOUser makes an account that signs in only through the identity
// provider: its password hash is of random bytes nobody knows, so password
// login can never succeed for it.
func (s *Store) CreateSSOUser(ctx context.Context, username, passwordHash, role, source, externalID string) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, username, password_hash, must_change_password, role, auth_source, external_id) VALUES (?, ?, ?, 0, ?, ?, ?)`,
		id, username, passwordHash, role, source, externalID)
	if err != nil {
		return "", fmt.Errorf("creating sso user %s: %w", username, err)
	}
	return id, nil
}

// LinkUserToSSO ties an existing local account to an identity-provider subject.
func (s *Store) LinkUserToSSO(ctx context.Context, userID, source, externalID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET auth_source = ?, external_id = ? WHERE id = ?`, source, externalID, userID)
	return err
}

// GetUserAuthSource reports how an account signs in ('local' or 'oidc').
func (s *Store) GetUserAuthSource(ctx context.Context, userID string) (string, error) {
	var src string
	err := s.db.QueryRowContext(ctx, `SELECT auth_source FROM users WHERE id = ?`, userID).Scan(&src)
	return src, err
}
