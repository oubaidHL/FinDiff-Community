// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestExpiredSessionsAreForgotten(t *testing.T) {
	s := New(nil)
	u := &store.User{ID: "1", Username: "ada"}
	old, err := s.StartSession(u)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	sess := s.sessions[old]
	sess.expiresAt = time.Now().Add(-time.Second)
	s.sessions[old] = sess
	s.mu.Unlock()
	if _, err := s.StartSession(u); err != nil { // nobody asks for the old one again
		t.Fatal(err)
	}
	if len(s.sessions) != 1 {
		t.Errorf("%d sessions kept, want 1", len(s.sessions))
	}
}
