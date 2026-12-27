// SPDX-License-Identifier: AGPL-3.0-only

// Package auth provides a minimal single-admin login: one user, a bcrypt
// password hash, and an in-memory session token handed out as a cookie. Good
// enough to keep a tool holding financial DB credentials from sitting wide
// open on the network; not a multi-user/RBAC system.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/networkini/findiff/backend/internal/store"
)

const (
	SessionCookieName = "findiff_session"
	sessionTTL        = 24 * time.Hour
)

type session struct {
	userID    string
	username  string
	expiresAt time.Time
}

// Session is the public view of a validated session — returned by
// ValidateToken so callers can look up whichever fields they need without
// this package exposing its internal session map.
type Session struct {
	UserID   string
	Username string
}

type Service struct {
	store    *store.Store
	mu       sync.Mutex
	sessions map[string]session
}

func New(s *store.Store) *Service {
	return &Service{store: s, sessions: map[string]session{}}
}

func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hashing password: %w", err)
	}
	return string(hash), nil
}

// ErrWrongPassword is returned by ChangePassword when the current password does not match.
var ErrWrongPassword = errors.New("current password is incorrect")

// ChangePassword requires the current password to be presented — even
// though the session cookie already proves this browser is logged in, a
// password change is sensitive enough (and the forced first-login flow
// specifically hands out a temporary password someone else may have seen)
// that re-confirming it here is worth the extra step.
func (s *Service) ChangePassword(ctx context.Context, userID, currentPassword, newPassword string) error {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user == nil {
		return fmt.Errorf("user not found")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(currentPassword)); err != nil {
		return ErrWrongPassword
	}
	if len(newPassword) < 8 {
		return fmt.Errorf("new password must be at least 8 characters")
	}

	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	return s.store.UpdatePassword(ctx, userID, hash)
}

// ErrTwoFactorRequired is returned by Login for an account with 2FA enabled:
// the password alone must never be enough, so callers have to go through the
// challenge flow (CheckPassword -> CreateChallenge -> second factor -> StartSession).
var ErrTwoFactorRequired = fmt.Errorf("two-factor authentication required")

var unknownUserHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("no account has this password"), bcrypt.DefaultCost)
	return h
})

// CheckPassword verifies credentials without creating a session. An unknown
// user and a wrong password are indistinguishable to the caller.
func (s *Service) CheckPassword(ctx context.Context, username, password string) (*store.User, error) {
	user, err := s.store.GetUserByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	if user == nil {
		// Take as long as for a real account, so the answer time does not tell which names exist.
		_ = bcrypt.CompareHashAndPassword(unknownUserHash(), []byte(password))
		return nil, fmt.Errorf("invalid username or password")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, fmt.Errorf("invalid username or password")
	}
	return user, nil
}

// StartSession issues a fresh session token for an already-authenticated user.
func (s *Service) StartSession(user *store.User) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	for tok, sess := range s.sessions { // drop expired ones so the map cannot grow without bound
		if time.Now().After(sess.expiresAt) {
			delete(s.sessions, tok)
		}
	}
	s.sessions[token] = session{userID: user.ID, username: user.Username, expiresAt: time.Now().Add(sessionTTL)}
	s.mu.Unlock()
	return token, nil
}

// Login verifies credentials and returns a fresh session token on success.
// Accounts with 2FA enabled get ErrTwoFactorRequired instead of a session.
func (s *Service) Login(ctx context.Context, username, password string) (string, error) {
	user, err := s.CheckPassword(ctx, username, password)
	if err != nil {
		return "", err
	}
	if user.TOTPEnabled {
		return "", ErrTwoFactorRequired
	}
	return s.StartSession(user)
}

func (s *Service) Logout(token string) {
	s.mu.Lock()
	delete(s.sessions, token)
	s.mu.Unlock()
}

// EndOtherSessions signs a user out everywhere except in the session keepToken.
func (s *Service) EndOtherSessions(userID, keepToken string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for tok, sess := range s.sessions {
		if sess.userID == userID && tok != keepToken {
			delete(s.sessions, tok)
		}
	}
}

func (s *Service) ValidateToken(token string) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, found := s.sessions[token]
	if !found || time.Now().After(sess.expiresAt) {
		delete(s.sessions, token)
		return Session{}, false
	}
	return Session{UserID: sess.userID, Username: sess.username}, true
}

// contextKey avoids collisions with any other package that might also
// stash a value on the request context under a plain string key.
type contextKey string

const sessionContextKey contextKey = "findiff_session"

// SessionFromContext retrieves the session a request handler needs
// (currently just the user id, for self-service password changes) without
// re-parsing the cookie or re-validating the token a second time.
func SessionFromContext(ctx context.Context) (Session, bool) {
	sess, ok := ctx.Value(sessionContextKey).(Session)
	return sess, ok
}

// Middleware rejects any request without a valid session cookie. Applied to
// every /api/* route except /api/auth/login and /api/health.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(SessionCookieName)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		sess, ok := s.ValidateToken(cookie.Value)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), sessionContextKey, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating session token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// VerifyHash reports whether plain matches a bcrypt hash made by HashPassword.
func VerifyHash(hash, plain string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}
