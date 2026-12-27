// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const (
	RequestPending   = "pending"
	RequestApproved  = "approved"
	RequestRejected  = "rejected"
	RequestCancelled = "cancelled"
)

type ShareRequest struct {
	ID             string     `json:"id"`
	JobID          string     `json:"job_id"`
	DatabaseName   string     `json:"database_name"`
	RequestedBy    string     `json:"requested_by"`
	Reason         string     `json:"reason"`
	TTLHours       int        `json:"ttl_hours"`
	MaxDownloads   int        `json:"max_downloads"`
	RecipientEmail string     `json:"recipient_email"`
	Status         string     `json:"status"`
	DecidedBy      string     `json:"decided_by"`
	DecidedAt      *time.Time `json:"decided_at"`
	DecisionNote   string     `json:"decision_note"`
	ShareID        string     `json:"share_id"`
	LinkAvailable  bool       `json:"link_available"` // the requester has a link waiting to be revealed
	CreatedAt      time.Time  `json:"created_at"`
}

const shareRequestCols = `r.id, r.job_id, COALESCE(j.database_name, ''), r.requested_by, r.reason, r.ttl_hours, r.max_downloads, r.recipient_email, r.status, r.decided_by, r.decided_at, r.decision_note, r.share_id, r.link_encrypted <> '', r.created_at`
const shareRequestFrom = ` FROM dump_share_requests r LEFT JOIN dump_jobs j ON j.id = r.job_id`

func scanShareRequest(row rowScanner) (*ShareRequest, error) {
	var r ShareRequest
	var decided sql.NullTime
	var link int
	if err := row.Scan(&r.ID, &r.JobID, &r.DatabaseName, &r.RequestedBy, &r.Reason, &r.TTLHours, &r.MaxDownloads, &r.RecipientEmail, &r.Status, &r.DecidedBy, &decided, &r.DecisionNote, &r.ShareID, &link, &r.CreatedAt); err != nil {
		return nil, err
	}
	if decided.Valid {
		t := decided.Time
		r.DecidedAt = &t
	}
	r.LinkAvailable = link != 0
	return &r, nil
}

func (s *Store) CreateShareRequest(ctx context.Context, r ShareRequest) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO dump_share_requests (id, job_id, requested_by, reason, ttl_hours, max_downloads, recipient_email, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, r.JobID, r.RequestedBy, r.Reason, r.TTLHours, r.MaxDownloads, r.RecipientEmail, time.Now().UTC())
	if err != nil {
		return "", fmt.Errorf("creating share request: %w", err)
	}
	return id, nil
}

func (s *Store) GetShareRequest(ctx context.Context, id string) (*ShareRequest, error) {
	r, err := scanShareRequest(s.db.QueryRowContext(ctx, `SELECT `+shareRequestCols+shareRequestFrom+` WHERE r.id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return r, err
}

// ListShareRequests filters by status and/or requester when non-empty, newest first.
func (s *Store) ListShareRequests(ctx context.Context, status, requestedBy string) ([]ShareRequest, error) {
	q := `SELECT ` + shareRequestCols + shareRequestFrom + ` WHERE 1=1`
	var args []any
	if status != "" {
		q += ` AND r.status = ?`
		args = append(args, status)
	}
	if requestedBy != "" {
		q += ` AND r.requested_by = ?`
		args = append(args, requestedBy)
	}
	q += ` ORDER BY r.created_at DESC LIMIT 200`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ShareRequest, 0)
	for rows.Next() {
		r, err := scanShareRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// DecideShareRequest moves a request out of "pending", once: it returns false if it was
// already decided (or cancelled), so two admins acting together cannot both win.
func (s *Store) DecideShareRequest(ctx context.Context, id, status, by, note, shareID, linkEncrypted string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE dump_share_requests SET status = ?, decided_by = ?, decided_at = ?, decision_note = ?, share_id = ?, link_encrypted = ? WHERE id = ? AND status = 'pending'`,
		status, by, time.Now().UTC(), note, shareID, linkEncrypted, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// CancelShareRequest lets the requester withdraw their own pending request.
func (s *Store) CancelShareRequest(ctx context.Context, id, requestedBy string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE dump_share_requests SET status = 'cancelled', decided_at = ? WHERE id = ? AND requested_by = ? AND status = 'pending'`,
		time.Now().UTC(), id, requestedBy)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// TakeShareRequestLink returns the requester's link exactly once and wipes it. The read
// and the wipe are one transaction, and the wipe is conditional on the value just read,
// so two simultaneous reveals cannot both receive it.
func (s *Store) TakeShareRequestLink(ctx context.Context, id, requestedBy string) (string, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	var enc string
	err = tx.QueryRowContext(ctx, `SELECT link_encrypted FROM dump_share_requests WHERE id = ? AND requested_by = ? AND status = 'approved'`, id, requestedBy).Scan(&enc)
	if err == sql.ErrNoRows || (err == nil && enc == "") {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE dump_share_requests SET link_encrypted = '' WHERE id = ? AND link_encrypted = ?`, id, enc)
	if err != nil {
		return "", false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", false, nil
	}
	if err := tx.Commit(); err != nil {
		return "", false, err
	}
	return enc, true, nil
}
