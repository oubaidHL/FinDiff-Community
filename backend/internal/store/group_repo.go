// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
)

type TableGroup struct {
	ID          string
	DatabaseID  string
	Name        string
	Description string
}

func (s *Store) CreateTableGroup(ctx context.Context, g TableGroup) (string, error) {
	if g.ID == "" {
		g.ID = NewID()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO table_groups (id, database_id, name, description) VALUES (?, ?, ?, ?)`,
		g.ID, g.DatabaseID, g.Name, g.Description)
	if err != nil {
		return "", fmt.Errorf("creating table group %q: %w", g.Name, err)
	}
	return g.ID, nil
}

func (s *Store) UpdateTableGroup(ctx context.Context, id, name, description string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE table_groups SET name = ?, description = ? WHERE id = ?`, name, description, id)
	if err != nil {
		return fmt.Errorf("updating table group %s: %w", id, err)
	}
	return nil
}

// DeleteTableGroup removes the group and un-assigns any tables that
// belonged to it — deleting a group is not meant to un-monitor its tables.
func (s *Store) DeleteTableGroup(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting delete-group transaction: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `UPDATE table_mappings SET group_id = NULL WHERE group_id = ?`, id); err != nil {
		return fmt.Errorf("un-assigning tables from group %s: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM table_groups WHERE id = ?`, id); err != nil {
		return fmt.Errorf("deleting table group %s: %w", id, err)
	}
	return tx.Commit()
}

func (s *Store) ListTableGroups(ctx context.Context, databaseID string) ([]TableGroup, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, database_id, name, description FROM table_groups WHERE database_id = ? ORDER BY name`, databaseID)
	if err != nil {
		return nil, fmt.Errorf("listing table groups: %w", err)
	}
	defer rows.Close()

	result := make([]TableGroup, 0)
	for rows.Next() {
		var g TableGroup
		var description sql.NullString
		if err := rows.Scan(&g.ID, &g.DatabaseID, &g.Name, &description); err != nil {
			return nil, fmt.Errorf("scanning table group: %w", err)
		}
		g.Description = description.String
		result = append(result, g)
	}
	return result, rows.Err()
}
