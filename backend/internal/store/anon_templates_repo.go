// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// AnonTemplate is a named set of anonymisation rules. The rules stay opaque JSON here: the
// dumps package owns their meaning, so the store does not depend on it.
type AnonTemplate struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	RulesJSON   string    `json:"-"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

const anonTemplateCols = `id, name, description, rules_json, created_by, created_at, updated_at`

func scanAnonTemplate(row rowScanner) (*AnonTemplate, error) {
	var t AnonTemplate
	if err := row.Scan(&t.ID, &t.Name, &t.Description, &t.RulesJSON, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) CreateAnonTemplate(ctx context.Context, t AnonTemplate) (string, error) {
	id := NewID()
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO anonymization_templates (`+anonTemplateCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, t.Name, t.Description, t.RulesJSON, t.CreatedBy, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return "", fmt.Errorf("a template named %q already exists", t.Name)
		}
		return "", fmt.Errorf("creating template: %w", err)
	}
	return id, nil
}

func (s *Store) GetAnonTemplate(ctx context.Context, id string) (*AnonTemplate, error) {
	t, err := scanAnonTemplate(s.db.QueryRowContext(ctx, `SELECT `+anonTemplateCols+` FROM anonymization_templates WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

func (s *Store) ListAnonTemplates(ctx context.Context) ([]AnonTemplate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+anonTemplateCols+` FROM anonymization_templates ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AnonTemplate, 0)
	for rows.Next() {
		t, err := scanAnonTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAnonTemplate(ctx context.Context, t AnonTemplate) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE anonymization_templates SET name = ?, description = ?, rules_json = ?, updated_at = ? WHERE id = ?`,
		t.Name, t.Description, t.RulesJSON, time.Now().UTC(), t.ID)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return fmt.Errorf("a template named %q already exists", t.Name)
	}
	return err
}

func (s *Store) DeleteAnonTemplate(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM anonymization_templates WHERE id = ?`, id)
	return err
}
