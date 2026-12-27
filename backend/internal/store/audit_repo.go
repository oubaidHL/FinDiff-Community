// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"time"
)

type AuditEntry struct {
	ID        string    `json:"id"`
	ActorID   string    `json:"actor_id"`
	ActorName string    `json:"actor_name"`
	Method    string    `json:"method"`
	Route     string    `json:"route"`
	Params    string    `json:"params"`
	Body      string    `json:"body"`
	Status    int       `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type AuditFilter struct {
	Actor    string // substring match on actor_name
	Method   string // exact
	Route    string // substring match on route
	Outcome  string // "ok" (<400), "denied" (401/403), "failed" (other >=400)
	From, To *time.Time
	Limit    int
	Offset   int
}

func (s *Store) InsertAuditEntry(ctx context.Context, e AuditEntry) error {
	if e.ID == "" {
		e.ID = NewID()
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_log (id, actor_id, actor_name, method, route, params_json, body_json, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.ActorID, e.ActorName, e.Method, e.Route, e.Params, e.Body, e.Status, e.CreatedAt.UTC())
	if err != nil {
		return fmt.Errorf("inserting audit_log: %w", err)
	}
	return nil
}

func buildAuditWhere(f AuditFilter) (string, []interface{}) {
	clause := " WHERE 1=1"
	var args []interface{}
	if f.Actor != "" {
		clause += " AND actor_name LIKE ?"
		args = append(args, "%"+f.Actor+"%")
	}
	if f.Method != "" {
		clause += " AND method = ?"
		args = append(args, f.Method)
	}
	if f.Route != "" {
		clause += " AND route LIKE ?"
		args = append(args, "%"+f.Route+"%")
	}
	switch f.Outcome {
	case "ok":
		clause += " AND status < 400"
	case "denied":
		clause += " AND status IN (401, 403)"
	case "failed":
		clause += " AND status >= 400 AND status NOT IN (401, 403)"
	}
	if f.From != nil {
		clause += " AND created_at >= ?"
		args = append(args, f.From.UTC())
	}
	if f.To != nil {
		clause += " AND created_at <= ?"
		args = append(args, f.To.UTC())
	}
	return clause, args
}

func (s *Store) ListAuditEntries(ctx context.Context, f AuditFilter) ([]AuditEntry, error) {
	where, args := buildAuditWhere(f)
	query := `SELECT id, actor_id, actor_name, method, route, COALESCE(params_json,''), COALESCE(body_json,''), status, created_at FROM audit_log` + where + ` ORDER BY created_at DESC, id DESC`
	if f.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, f.Limit)
		if f.Offset > 0 {
			query += " OFFSET ?"
			args = append(args, f.Offset)
		}
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing audit_log: %w", err)
	}
	defer rows.Close()

	out := make([]AuditEntry, 0)
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.ActorID, &e.ActorName, &e.Method, &e.Route, &e.Params, &e.Body, &e.Status, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning audit_log: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) CountAuditEntries(ctx context.Context, f AuditFilter) (int64, error) {
	where, args := buildAuditWhere(f)
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`+where, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting audit_log: %w", err)
	}
	return n, nil
}
