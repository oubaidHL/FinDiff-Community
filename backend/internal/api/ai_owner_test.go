// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/auth"
)

// Every route that names a conversation, tried by its owner, by another viewer
// and by an administrator, on the viewer's own chat and on an old one without owner.
func TestCopilotConversationsArePrivate(t *testing.T) {
	routes := []struct{ name, method, suffix, body string }{
		{"open", "GET", "", ""},
		{"rename", "PUT", "", `{"title":"renamed"}`},
		{"ask", "POST", "/messages", `{"question":"hello"}`},
		{"ask, streamed", "POST", "/messages?stream=1", `{"question":"hello"}`},
		{"attach a file", "POST", "/attachments?filename=a.txt", "text"},
		{"delete", "DELETE", "", ""},
	}
	for _, rt := range routes {
		t.Run(rt.name, func(t *testing.T) {
			a := newTestApp(t)
			ctx := context.Background()
			ownerID := a.addUser("vera", auth.RoleViewer)
			a.addUser("victor", auth.RoleViewer)
			a.addUser("edith", auth.RoleEditor)
			a.addUser("ada", auth.RoleAdmin)
			who := map[string]string{}
			for _, n := range []string{"vera", "victor", "edith", "ada"} {
				who[n] = a.signIn(n)
			}
			newChat := func(ownerless bool) string {
				id, err := a.store.CreateAIConversation(ctx, ownerID, "private title", nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := a.store.InsertAIMessage(ctx, id, "user", "private question"); err != nil {
					t.Fatal(err)
				}
				if ownerless {
					if _, err := a.store.DB().Exec(`UPDATE ai_conversations SET user_id = NULL WHERE id = ?`, id); err != nil {
						t.Fatal(err)
					}
				}
				return id
			}
			check := func(chat, user string, allowed bool) {
				t.Helper()
				r := a.call(who[user], rt.method, "/api/ai/conversations/"+chat+rt.suffix, rt.body)
				if !allowed {
					if r.status != 404 || strings.Contains(r.body, "private") {
						t.Errorf("%s: got %d %s, want 404", user, r.status, r.body)
					}
					c, _ := a.store.GetAIConversation(ctx, chat)
					msgs, _ := a.store.ListAIMessages(ctx, chat)
					files, _ := a.store.ListAIAttachments(ctx, chat)
					if c == nil || c.Title != "private title" || len(msgs) != 1 || len(files) != 0 {
						t.Errorf("%s: a refused request changed the conversation", user)
					}
					return
				}
				// No AI provider is set up here, so a question gets past the check and then fails (502).
				if r.status == 404 || r.status == 403 || r.status == 401 {
					t.Errorf("%s: got %d %s, want access", user, r.status, r.body)
				}
			}
			chat, old := newChat(false), newChat(true)
			for _, u := range []string{"victor", "edith", "ada"} {
				check(chat, u, false)
			}
			for _, u := range []string{"vera", "victor", "edith"} {
				check(old, u, false)
			}
			check(chat, "vera", true)
			check(old, "ada", true)
		})
	}
}

func TestCopilotListShowsOwnConversations(t *testing.T) {
	a := newTestApp(t)
	for n, role := range map[string]string{"vera": auth.RoleViewer, "victor": auth.RoleViewer, "ada": auth.RoleAdmin} {
		a.addUser(n, role)
	}
	create := func(name string) string {
		r := a.call(a.signIn(name), "POST", "/api/ai/conversations", `{}`)
		var v struct{ ID string }
		if json.Unmarshal([]byte(r.body), &v); v.ID == "" {
			t.Fatalf("create: %d %s", r.status, r.body)
		}
		return v.ID
	}
	vera, ada, old := create("vera"), create("ada"), create("vera")
	if _, err := a.store.DB().Exec(`UPDATE ai_conversations SET user_id = NULL WHERE id = ?`, old); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]string{"vera": {vera}, "victor": {}, "ada": {ada, old}} {
		r := a.call(a.signIn(name), "GET", "/api/ai/conversations", "")
		var list []struct{ ID string }
		if err := json.Unmarshal([]byte(r.body), &list); err != nil {
			t.Fatal(err)
		}
		if len(list) != len(want) {
			t.Errorf("%s sees %d conversations, want %d", name, len(list), len(want))
		}
		for _, id := range want {
			if !strings.Contains(r.body, id) {
				t.Errorf("%s does not see %s", name, id)
			}
		}
	}
}

func TestDeletingAUserDeletesTheirConversations(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()
	veraID := a.addUser("vera", auth.RoleViewer)
	adaID := a.addUser("ada", auth.RoleAdmin)
	vera, ada := a.signIn("vera"), a.signIn("ada")
	chat, _ := a.store.CreateAIConversation(ctx, veraID, "", nil)
	kept, _ := a.store.CreateAIConversation(ctx, adaID, "", nil)
	for c, cookie := range map[string]string{chat: vera, kept: ada} {
		if r := a.call(cookie, "POST", "/api/ai/conversations/"+c+"/attachments?filename=a.txt", "text"); r.status != 200 {
			t.Fatalf("attach: %d %s", r.status, r.body)
		}
		if _, err := a.store.InsertAIMessage(ctx, c, "user", "q"); err != nil {
			t.Fatal(err)
		}
	}
	gone, _ := a.store.ListAIAttachments(ctx, chat)
	stays, _ := a.store.ListAIAttachments(ctx, kept)

	if r := a.call(ada, "DELETE", "/api/users/"+veraID, ""); r.status != 200 {
		t.Fatalf("delete user: %d %s", r.status, r.body)
	}
	if _, err := os.Stat(gone[0].StoragePath); !os.IsNotExist(err) {
		t.Error("the deleted user's file is still on disk")
	}
	if _, err := os.Stat(stays[0].StoragePath); err != nil {
		t.Error("another user's file was deleted")
	}
	for table, want := range map[string]int{"ai_conversations": 1, "ai_messages": 1, "ai_attachments": 1} {
		var n int
		if err := a.store.DB().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d rows left (%v), want %d", table, n, err, want)
		}
	}
	// The same name again is a new account and starts empty.
	a.addUser("vera", auth.RoleViewer)
	if r := a.call(a.signIn("vera"), "GET", "/api/ai/conversations", ""); strings.TrimSpace(r.body) != "[]" {
		t.Errorf("a new account with the same name sees %s", r.body)
	}
}
