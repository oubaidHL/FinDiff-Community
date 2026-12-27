// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type DigestItem struct {
	ID          string
	ChannelID   string
	PayloadJSON string
	CreatedAt   time.Time
}

func (s *Store) EnqueueDigestItem(ctx context.Context, channelID, payloadJSON string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO alert_digest_queue (id, channel_id, payload_json, created_at) VALUES (?, ?, ?, ?)`,
		NewID(), channelID, payloadJSON, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("queueing digest item: %w", err)
	}
	return nil
}

// ListDigestItems returns a channel's queued items oldest first.
func (s *Store) ListDigestItems(ctx context.Context, channelID string) ([]DigestItem, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, channel_id, payload_json, created_at FROM alert_digest_queue WHERE channel_id = ? ORDER BY created_at, id`, channelID)
	if err != nil {
		return nil, fmt.Errorf("listing digest queue: %w", err)
	}
	defer rows.Close()
	out := make([]DigestItem, 0)
	for rows.Next() {
		var it DigestItem
		if err := rows.Scan(&it.ID, &it.ChannelID, &it.PayloadJSON, &it.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning digest item: %w", err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) DeleteDigestItems(ctx context.Context, ids []string) error {
	const chunk = 10000 // SQLite accepts 32766 values in one statement
	for len(ids) > 0 {
		n := min(chunk, len(ids))
		args := make([]interface{}, n)
		for i, id := range ids[:n] {
			args[i] = id
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", n), ",")
		if _, err := s.db.ExecContext(ctx, `DELETE FROM alert_digest_queue WHERE id IN (`+placeholders+`)`, args...); err != nil {
			return fmt.Errorf("deleting digest items: %w", err)
		}
		ids = ids[n:]
	}
	return nil
}

// CountDigestItems is the total queued across all channels.
func (s *Store) CountDigestItems(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM alert_digest_queue`).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting digest queue: %w", err)
	}
	return n, nil
}
