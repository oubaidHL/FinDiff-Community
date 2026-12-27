// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type AIConversation struct {
	ID         string
	UserID     *string // the owner; nil for conversations from before owners were recorded
	Title      string
	DatabaseID *string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

type AIMessage struct {
	ID             string
	ConversationID string
	Role           string // "user" or "assistant"
	Content        string
	CreatedAt      time.Time
}

type AIAttachment struct {
	ID             string
	ConversationID string
	MessageID      *string
	Filename       string
	ContentType    string
	SizeBytes      int64
	StoragePath    string
	CreatedAt      time.Time
}

func (s *Store) CreateAIConversation(ctx context.Context, userID, title string, databaseID *string) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ai_conversations (id, user_id, title, database_id) VALUES (?, ?, ?, ?)`,
		id, userID, title, databaseID)
	if err != nil {
		return "", fmt.Errorf("creating AI conversation: %w", err)
	}
	return id, nil
}

const aiConversationColumns = `id, user_id, title, database_id, created_at, updated_at`

func scanAIConversation(scan func(...any) error) (AIConversation, error) {
	var c AIConversation
	var userID, databaseID sql.NullString
	if err := scan(&c.ID, &userID, &c.Title, &databaseID, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return c, err
	}
	if userID.Valid {
		c.UserID = &userID.String
	}
	if databaseID.Valid {
		c.DatabaseID = &databaseID.String
	}
	return c, nil
}

func (s *Store) queryAIConversations(ctx context.Context, where string, args ...any) ([]AIConversation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+aiConversationColumns+` FROM ai_conversations `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("listing AI conversations: %w", err)
	}
	defer rows.Close()

	result := make([]AIConversation, 0)
	for rows.Next() {
		c, err := scanAIConversation(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scanning AI conversation: %w", err)
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

// ListAIConversations returns one user's conversations, plus the ones without an
// owner if includeOwnerless is set. Most recently active first, so a continued
// conversation naturally floats to the top of the sidebar.
func (s *Store) ListAIConversations(ctx context.Context, userID string, includeOwnerless bool) ([]AIConversation, error) {
	return s.queryAIConversations(ctx, `WHERE user_id = ? OR (? AND user_id IS NULL) ORDER BY updated_at DESC`, userID, includeOwnerless)
}

func (s *Store) GetAIConversation(ctx context.Context, id string) (*AIConversation, error) {
	c, err := scanAIConversation(s.db.QueryRowContext(ctx,
		`SELECT `+aiConversationColumns+` FROM ai_conversations WHERE id = ?`, id).Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetching AI conversation %s: %w", id, err)
	}
	return &c, nil
}

// RenameAIConversationIfUntitled sets a title only if one hasn't been set
// yet — used to auto-title a new conversation from its first question
// without ever overwriting a title the user (or a later feature) set.
func (s *Store) RenameAIConversationIfUntitled(ctx context.Context, id, title string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE ai_conversations SET title = ? WHERE id = ? AND title = ''`, title, id)
	if err != nil {
		return fmt.Errorf("titling AI conversation %s: %w", id, err)
	}
	return nil
}

// RenameAIConversation sets the title unconditionally — the user
// explicitly choosing a name, unlike the auto-title-from-first-question
// case above.
func (s *Store) RenameAIConversation(ctx context.Context, id, title string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ai_conversations SET title = ? WHERE id = ?`, title, id)
	if err != nil {
		return fmt.Errorf("renaming AI conversation %s: %w", id, err)
	}
	return nil
}

func (s *Store) TouchAIConversation(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ai_conversations SET updated_at = CURRENT_TIMESTAMP WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("touching AI conversation %s: %w", id, err)
	}
	return nil
}

// DeleteAIConversation removes a conversation and its messages/attachment
// records. The caller is responsible for deleting the attachments'
// underlying files first (ListAIAttachments to find the paths) — this repo
// layer doesn't touch the filesystem.
func (s *Store) DeleteAIConversation(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting AI conversation delete transaction: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_attachments WHERE conversation_id = ?`, id); err != nil {
		return fmt.Errorf("deleting AI attachments for %s: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_messages WHERE conversation_id = ?`, id); err != nil {
		return fmt.Errorf("deleting AI messages for %s: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_conversations WHERE id = ?`, id); err != nil {
		return fmt.Errorf("deleting AI conversation %s: %w", id, err)
	}
	return tx.Commit()
}

func (s *Store) InsertAIMessage(ctx context.Context, conversationID, role, content string) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ai_messages (id, conversation_id, role, content) VALUES (?, ?, ?, ?)`,
		id, conversationID, role, content)
	if err != nil {
		return "", fmt.Errorf("inserting AI message: %w", err)
	}
	return id, nil
}

func (s *Store) ListAIMessages(ctx context.Context, conversationID string) ([]AIMessage, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, conversation_id, role, content, created_at
		FROM ai_messages WHERE conversation_id = ? ORDER BY created_at`, conversationID)
	if err != nil {
		return nil, fmt.Errorf("listing AI messages: %w", err)
	}
	defer rows.Close()

	result := make([]AIMessage, 0)
	for rows.Next() {
		var m AIMessage
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.Role, &m.Content, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning AI message: %w", err)
		}
		result = append(result, m)
	}
	return result, rows.Err()
}

// InsertAIAttachment sets CreatedAt on the passed-in struct (rather than
// leaving it to SQLite's DEFAULT CURRENT_TIMESTAMP) so the caller has the
// real timestamp immediately — e.g. to return it in an API response —
// without a second round trip to read it back.
func (s *Store) InsertAIAttachment(ctx context.Context, a *AIAttachment) error {
	if a.ID == "" {
		a.ID = NewID()
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO ai_attachments (id, conversation_id, message_id, filename, content_type, size_bytes, storage_path, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.ConversationID, a.MessageID, a.Filename, a.ContentType, a.SizeBytes, a.StoragePath, a.CreatedAt)
	if err != nil {
		return fmt.Errorf("inserting AI attachment: %w", err)
	}
	return nil
}

func (s *Store) ListAIAttachments(ctx context.Context, conversationID string) ([]AIAttachment, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, conversation_id, message_id, filename, content_type, size_bytes, storage_path, created_at
		FROM ai_attachments WHERE conversation_id = ? ORDER BY created_at`, conversationID)
	if err != nil {
		return nil, fmt.Errorf("listing AI attachments: %w", err)
	}
	defer rows.Close()

	result := make([]AIAttachment, 0)
	for rows.Next() {
		var a AIAttachment
		var messageID sql.NullString
		if err := rows.Scan(&a.ID, &a.ConversationID, &messageID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.StoragePath, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning AI attachment: %w", err)
		}
		if messageID.Valid {
			a.MessageID = &messageID.String
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

func (s *Store) GetAIAttachment(ctx context.Context, id string) (*AIAttachment, error) {
	var a AIAttachment
	var messageID sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT id, conversation_id, message_id, filename, content_type, size_bytes, storage_path, created_at
		FROM ai_attachments WHERE id = ?`, id).
		Scan(&a.ID, &a.ConversationID, &messageID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.StoragePath, &a.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetching AI attachment %s: %w", id, err)
	}
	if messageID.Valid {
		a.MessageID = &messageID.String
	}
	return &a, nil
}

// ListStaleAIConversations returns conversations whose last activity is
// older than cutoff — what the retention job prunes. Kept as a read-only
// listing (rather than a direct DELETE) so the caller can remove each
// conversation's attachment files from disk before removing the DB rows.
func (s *Store) ListStaleAIConversations(ctx context.Context, cutoff time.Time) ([]AIConversation, error) {
	return s.queryAIConversations(ctx, `WHERE updated_at < ?`, cutoff)
}
