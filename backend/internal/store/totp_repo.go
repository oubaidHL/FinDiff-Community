// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type TOTPState struct {
	PendingEncrypted string
	SecretEncrypted  string
	Enabled          bool
	LastStep         int64
}

func (s *Store) GetTOTPState(ctx context.Context, userID string) (*TOTPState, error) {
	var st TOTPState
	var pending, secret sql.NullString
	var enabled int
	err := s.db.QueryRowContext(ctx,
		`SELECT totp_pending_encrypted, totp_secret_encrypted, totp_enabled, totp_last_step FROM users WHERE id = ?`, userID).
		Scan(&pending, &secret, &enabled, &st.LastStep)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading totp state: %w", err)
	}
	st.PendingEncrypted, st.SecretEncrypted, st.Enabled = pending.String, secret.String, enabled != 0
	return &st, nil
}

// SetTOTPPending stores a not-yet-confirmed secret (restarting setup simply
// replaces it). It never touches an already-enabled secret.
func (s *Store) SetTOTPPending(ctx context.Context, userID, encrypted string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET totp_pending_encrypted = ? WHERE id = ?`, encrypted, userID)
	if err != nil {
		return fmt.Errorf("storing pending totp secret: %w", err)
	}
	return nil
}

// EnableTOTP atomically promotes the pending secret, records the step that
// proved possession (so that code can't be replayed at the next login) and
// replaces the recovery codes.
func (s *Store) EnableTOTP(ctx context.Context, userID, activeEncrypted string, step int64, recoveryHashes []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("enabling totp: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET totp_secret_encrypted = ?, totp_pending_encrypted = NULL, totp_enabled = 1, totp_last_step = ? WHERE id = ?`,
		activeEncrypted, step, userID); err != nil {
		return fmt.Errorf("enabling totp: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("clearing recovery codes: %w", err)
	}
	for _, h := range recoveryHashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_recovery_codes (id, user_id, code_hash) VALUES (?, ?, ?)`, NewID(), userID, h); err != nil {
			return fmt.Errorf("storing recovery code: %w", err)
		}
	}
	return tx.Commit()
}

// DisableTOTP removes every trace of a user's 2FA (secret, pending secret,
// recovery codes). Used both for self-service disable and admin reset.
func (s *Store) DisableTOTP(ctx context.Context, userID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("disabling totp: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET totp_secret_encrypted = NULL, totp_pending_encrypted = NULL, totp_enabled = 0, totp_last_step = 0 WHERE id = ?`, userID); err != nil {
		return fmt.Errorf("disabling totp: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("clearing recovery codes: %w", err)
	}
	return tx.Commit()
}

// AdvanceTOTPStep records a newly accepted step. It reports false when another
// request already used this step or a later one, which makes replay rejection
// atomic even under concurrent logins with the same code.
func (s *Store) AdvanceTOTPStep(ctx context.Context, userID string, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`, step, userID, step)
	if err != nil {
		return false, fmt.Errorf("advancing totp step: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

type RecoveryCode struct {
	ID   string
	Hash string
}

func (s *Store) ListUnusedRecoveryCodes(ctx context.Context, userID string) ([]RecoveryCode, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, code_hash FROM user_recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID)
	if err != nil {
		return nil, fmt.Errorf("listing recovery codes: %w", err)
	}
	defer rows.Close()
	var out []RecoveryCode
	for rows.Next() {
		var c RecoveryCode
		if err := rows.Scan(&c.ID, &c.Hash); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UseRecoveryCode marks a code used; false means it was already used (a
// concurrent request won), so it must not be honoured a second time.
func (s *Store) UseRecoveryCode(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE user_recovery_codes SET used_at = ? WHERE id = ? AND used_at IS NULL`, time.Now().UTC(), id)
	if err != nil {
		return false, fmt.Errorf("using recovery code: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}
