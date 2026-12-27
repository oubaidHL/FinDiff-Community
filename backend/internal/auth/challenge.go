// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"sync"
	"time"
)

const (
	challengeTTL         = 5 * time.Minute
	challengeMaxAttempts = 5
)

type challenge struct {
	userID    string
	username  string
	expiresAt time.Time
	attempts  int
}

// Challenges bridge the two login steps for 2FA accounts: the password step
// issues a short-lived opaque token (no session), and only the second-factor
// step can trade it for a session. A challenge dies after a few wrong codes or
// when it expires, so the second factor cannot be brute-forced against one
// token.
type Challenges struct {
	mu sync.Mutex
	m  map[string]*challenge
}

func NewChallenges() *Challenges { return &Challenges{m: map[string]*challenge{}} }

func (c *Challenges) Create(userID, username string) (string, error) {
	tok, err := randomToken()
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, v := range c.m { // opportunistic cleanup keeps the map bounded
		if now.After(v.expiresAt) {
			delete(c.m, k)
		}
	}
	c.m[tok] = &challenge{userID: userID, username: username, expiresAt: now.Add(challengeTTL)}
	return tok, nil
}

// Peek returns the user a live challenge belongs to without consuming it.
func (c *Challenges) Peek(tok string) (userID, username string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, found := c.m[tok]
	if !found || time.Now().After(ch.expiresAt) {
		delete(c.m, tok)
		return "", "", false
	}
	return ch.userID, ch.username, true
}

// Fail records a wrong second factor; the challenge is destroyed once the
// attempt budget is spent. It reports whether the challenge is still usable.
func (c *Challenges) Fail(tok string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, found := c.m[tok]
	if !found {
		return false
	}
	ch.attempts++
	if ch.attempts >= challengeMaxAttempts {
		delete(c.m, tok)
		return false
	}
	return true
}

// Complete consumes the challenge after a successful second factor.
func (c *Challenges) Complete(tok string) {
	c.mu.Lock()
	delete(c.m, tok)
	c.mu.Unlock()
}
