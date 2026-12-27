// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	ReviewOpen         = "open"
	ReviewAcknowledged = "acknowledged"
)

type EventComment struct {
	ID        string    `json:"id"`
	EventID   string    `json:"event_id"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// EventReviewUpdate carries only the fields being changed; nil leaves a field as is.
type EventReviewUpdate struct {
	Status    *string
	Assignee  *string
	TicketRef *string
}

func (s *Store) EventExists(ctx context.Context, id string) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM diff_events WHERE id = ?`, id).Scan(&n); err != nil {
		return false, fmt.Errorf("checking event: %w", err)
	}
	return n > 0, nil
}

// UpsertEventReview applies a partial update, creating the review row on first
// use. Fields not mentioned keep their stored values.
func (s *Store) UpsertEventReview(ctx context.Context, eventID string, u EventReviewUpdate, by string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("updating review: %w", err)
	}
	defer tx.Rollback()

	status, assignee, ticket, ackBy := ReviewOpen, "", "", ""
	_ = tx.QueryRowContext(ctx, `SELECT status, assignee, ticket_ref, acknowledged_by FROM event_reviews WHERE event_id = ?`, eventID).Scan(&status, &assignee, &ticket, &ackBy)
	if u.Status != nil {
		switch {
		case *u.Status == ReviewAcknowledged && status != ReviewAcknowledged:
			ackBy = by // the person who made the transition
		case *u.Status == ReviewOpen:
			ackBy = ""
		}
		status = *u.Status
	}
	if u.Assignee != nil {
		assignee = *u.Assignee
	}
	if u.TicketRef != nil {
		ticket = *u.TicketRef
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO event_reviews (event_id, status, assignee, ticket_ref, acknowledged_by, updated_by, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(event_id) DO UPDATE SET status = excluded.status, assignee = excluded.assignee, ticket_ref = excluded.ticket_ref, acknowledged_by = excluded.acknowledged_by, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		eventID, status, assignee, ticket, ackBy, by, time.Now().UTC()); err != nil {
		return fmt.Errorf("saving review: %w", err)
	}
	return tx.Commit()
}

// AcknowledgeEvents marks many events acknowledged in one transaction (the
// "acknowledge everything on this page" action), keeping any assignee/ticket.
// Unknown ids are ignored; the count of events actually acknowledged is returned.
func (s *Store) AcknowledgeEvents(ctx context.Context, ids []string, by string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("acknowledging events: %w", err)
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	n := 0
	for _, id := range ids {
		res, err := tx.ExecContext(ctx, `
			INSERT INTO event_reviews (event_id, status, acknowledged_by, updated_by, updated_at)
			SELECT id, 'acknowledged', ?1, ?1, ?2 FROM diff_events WHERE id = ?3
			ON CONFLICT(event_id) DO UPDATE SET
				acknowledged_by = CASE WHEN event_reviews.status = 'acknowledged' THEN event_reviews.acknowledged_by ELSE excluded.acknowledged_by END,
				status = 'acknowledged', updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			by, now, id)
		if err != nil {
			return 0, fmt.Errorf("acknowledging event: %w", err)
		}
		if c, _ := res.RowsAffected(); c > 0 {
			n++
		}
	}
	return n, tx.Commit()
}

func (s *Store) AddEventComment(ctx context.Context, eventID, author, body string) (*EventComment, error) {
	c := EventComment{ID: NewID(), EventID: eventID, Author: author, Body: body, CreatedAt: time.Now().UTC()}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO event_comments (id, event_id, author, body, created_at) VALUES (?, ?, ?, ?, ?)`,
		c.ID, c.EventID, c.Author, c.Body, c.CreatedAt); err != nil {
		return nil, fmt.Errorf("adding comment: %w", err)
	}
	return &c, nil
}

func (s *Store) ListEventComments(ctx context.Context, eventID string) ([]EventComment, error) {
	return s.listComments(ctx, `event_id = ?`, eventID)
}

// ListCommentsBefore returns the comments on every change detected before cutoff, by change.
func (s *Store) ListCommentsBefore(ctx context.Context, cutoff time.Time) (map[string][]EventComment, error) {
	all, err := s.listComments(ctx, `event_id IN (SELECT id FROM diff_events WHERE detected_at < ?)`, cutoff)
	if err != nil {
		return nil, err
	}
	out := map[string][]EventComment{}
	for _, c := range all {
		out[c.EventID] = append(out[c.EventID], c)
	}
	return out, nil
}

func (s *Store) listComments(ctx context.Context, where string, arg any) ([]EventComment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, event_id, author, body, created_at FROM event_comments WHERE `+where+` ORDER BY created_at, id`, arg)
	if err != nil {
		return nil, fmt.Errorf("listing comments: %w", err)
	}
	defer rows.Close()
	out := make([]EventComment, 0)
	for rows.Next() {
		var c EventComment
		if err := rows.Scan(&c.ID, &c.EventID, &c.Author, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListUsernames returns every username, for the assignee picker. Deliberately
// only names: no hashes, roles or 2FA state.
func (s *Store) ListUsernames(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT username FROM users ORDER BY username`)
	if err != nil {
		return nil, fmt.Errorf("listing usernames: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, strings.TrimSpace(u))
	}
	return out, rows.Err()
}

// pruneOrphanReviewsSQL removes reviews/comments whose event no longer exists
// (after retention pruning or deleting a monitored database).
var pruneOrphanReviewsSQL = []string{
	`DELETE FROM event_reviews WHERE event_id NOT IN (SELECT id FROM diff_events)`,
	`DELETE FROM event_comments WHERE event_id NOT IN (SELECT id FROM diff_events)`,
}

func (s *Store) PruneOrphanEventReviews(ctx context.Context) error {
	for _, q := range pruneOrphanReviewsSQL {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("pruning orphan reviews: %w", err)
		}
	}
	return nil
}
