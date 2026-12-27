// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store/migrations"
)

// A database made by 1.1.1 (every migration up to 0024) with a chat in it.
func TestOldConversationsSurviveTheOwnerColumn(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "findiff.db"))
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE schema_migrations (filename TEXT PRIMARY KEY, applied_at DATETIME DEFAULT CURRENT_TIMESTAMP)`)
	entries, _ := migrations.Files.ReadDir(".")
	for _, e := range entries {
		if e.Name() >= "0025" {
			continue
		}
		b, _ := migrations.Files.ReadFile(e.Name())
		exec(string(b))
		exec(`INSERT INTO schema_migrations (filename) VALUES (?)`, e.Name())
	}
	exec(`INSERT INTO ai_conversations (id, title) VALUES ('old', 'an old chat')`)
	exec(`INSERT INTO ai_messages (id, conversation_id, role, content) VALUES ('m', 'old', 'user', 'an old question')`)
	db.Close()

	for i := 0; i < 2; i++ { // the second start must not migrate again
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		c, err := s.GetAIConversation(ctx, "old")
		if err != nil || c == nil || c.Title != "an old chat" || c.UserID != nil {
			t.Fatalf("old chat: %+v, %v", c, err)
		}
		if m, _ := s.ListAIMessages(ctx, "old"); len(m) != 1 || m[0].Content != "an old question" {
			t.Errorf("old messages: %+v", m)
		}
		if l, _ := s.ListAIConversations(ctx, "someone", false); len(l) != 0 {
			t.Error("an old chat is listed for a normal user")
		}
		if l, _ := s.ListAIConversations(ctx, "someone", true); len(l) != 1 {
			t.Error("an old chat is not listed for an administrator")
		}
		if l, _ := s.ListStaleAIConversations(ctx, time.Now().Add(time.Hour)); len(l) != 1 {
			t.Error("retention no longer finds the old chat")
		}
		s.Close()
	}
}
