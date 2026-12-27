// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"strings"
	"sync"
	"time"
)

const (
	// maxFreeFailures is how many consecutive failed logins are allowed for one
	// username+IP before a lockout starts.
	maxFreeFailures = 5
	baseLockout     = 30 * time.Second
	maxLockout      = 15 * time.Minute
	// staleAfter drops idle entries so the map can't grow without bound.
	staleAfter = time.Hour
)

type loginAttempt struct {
	failures    int
	lockedUntil time.Time
	lastFailure time.Time
}

// LoginLimiter throttles repeated failed logins per username+IP. After
// maxFreeFailures consecutive failures each further failure locks the key out
// for an exponentially growing time (30s, 1m, 2m ... capped at 15m). A
// successful login clears the key. State is in memory only: a restart resets
// it, which is acceptable for brute-force throttling.
type LoginLimiter struct {
	mu       sync.Mutex
	attempts map[string]*loginAttempt
	busy     map[string]*keyLock
	now      func() time.Time
}

// keyLock lets one attempt per key run at a time; users counts holders and waiters.
type keyLock struct {
	sync.Mutex
	users int
}

func NewLoginLimiter() *LoginLimiter {
	return &LoginLimiter{attempts: map[string]*loginAttempt{}, busy: map[string]*keyLock{}, now: time.Now}
}

func limiterKey(username, ip string) string {
	return strings.ToLower(strings.TrimSpace(username)) + "|" + ip
}

// Hold makes attempts for the same username+IP take turns. Without it, requests
// sent at the same moment would all pass Allow before the first failure is
// counted, and the lockout could be sidestepped with parallel guesses. Call it
// before Allow and release it once the outcome is recorded.
func (l *LoginLimiter) Hold(username, ip string) (release func()) {
	key := limiterKey(username, ip)
	l.mu.Lock()
	k, ok := l.busy[key]
	if !ok {
		k = &keyLock{}
		l.busy[key] = k
	}
	k.users++
	l.mu.Unlock()

	k.Lock()
	return func() {
		k.Unlock()
		l.mu.Lock()
		if k.users--; k.users == 0 {
			delete(l.busy, key)
		}
		l.mu.Unlock()
	}
}

// Allow reports whether a login attempt may proceed. When it may not, the
// returned duration is how long until the lockout ends.
func (l *LoginLimiter) Allow(username, ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	a, ok := l.attempts[limiterKey(username, ip)]
	if !ok {
		return true, 0
	}
	if remaining := a.lockedUntil.Sub(l.now()); remaining > 0 {
		return false, remaining
	}
	return true, 0
}

// RecordFailure registers a failed attempt and returns the lockout it
// triggered (zero if the key is still within its free failures).
func (l *LoginLimiter) RecordFailure(username, ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.sweep(now)

	key := limiterKey(username, ip)
	a, ok := l.attempts[key]
	if !ok {
		a = &loginAttempt{}
		l.attempts[key] = a
	}
	a.failures++
	a.lastFailure = now

	if a.failures < maxFreeFailures {
		return 0
	}
	lockout := baseLockout
	for i := maxFreeFailures; i < a.failures && lockout < maxLockout; i++ {
		lockout *= 2
	}
	if lockout > maxLockout {
		lockout = maxLockout
	}
	a.lockedUntil = now.Add(lockout)
	return lockout
}

// RecordSuccess clears any failure history for the key.
func (l *LoginLimiter) RecordSuccess(username, ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, limiterKey(username, ip))
}

func (l *LoginLimiter) sweep(now time.Time) {
	for k, a := range l.attempts {
		if now.Sub(a.lastFailure) > staleAfter && now.After(a.lockedUntil) {
			delete(l.attempts, k)
		}
	}
}
