// SPDX-License-Identifier: AGPL-3.0-only

package auth

import "testing"

func TestChallengeLifecycle(t *testing.T) {
	c := NewChallenges()
	tok, err := c.Create("u1", "alice")
	if err != nil || tok == "" {
		t.Fatal(err)
	}
	if uid, name, ok := c.Peek(tok); !ok || uid != "u1" || name != "alice" {
		t.Fatalf("peek = %q %q %v", uid, name, ok)
	}
	if _, _, ok := c.Peek("bogus"); ok {
		t.Fatal("unknown challenge must not resolve")
	}
	c.Complete(tok)
	if _, _, ok := c.Peek(tok); ok {
		t.Fatal("completed challenge must be gone (single use)")
	}
}

func TestChallengeDiesAfterTooManyFailures(t *testing.T) {
	c := NewChallenges()
	tok, _ := c.Create("u1", "alice")
	for i := 1; i < challengeMaxAttempts; i++ {
		if !c.Fail(tok) {
			t.Fatalf("challenge died early at failure %d", i)
		}
	}
	if c.Fail(tok) {
		t.Fatal("challenge should be destroyed after the attempt budget is spent")
	}
	if _, _, ok := c.Peek(tok); ok {
		t.Fatal("destroyed challenge must not resolve")
	}
}

func TestExpiredChallengeIsRejected(t *testing.T) {
	c := NewChallenges()
	tok, _ := c.Create("u1", "alice")
	c.mu.Lock()
	c.m[tok].expiresAt = c.m[tok].expiresAt.Add(-2 * challengeTTL)
	c.mu.Unlock()
	if _, _, ok := c.Peek(tok); ok {
		t.Fatal("expired challenge must not resolve")
	}
}
