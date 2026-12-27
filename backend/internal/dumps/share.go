// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

const (
	DefaultShareTTL  = 24 * time.Hour
	MaxShareTTL      = 7 * 24 * time.Hour
	MaxShareDownload = 20

	codeTTL        = 10 * time.Minute
	codeResendGap  = 60 * time.Second
	codeMaxAttempt = 5  // wrong guesses before a code is burned and a new one is needed
	linkMaxAttempt = 10 // wrong guesses, over all codes, before the link itself is revoked
)

// ErrShareUnavailable is returned for every reason a link cannot be used
// (unknown, expired, revoked, exhausted) so a caller learns nothing by probing.
var ErrShareUnavailable = errors.New("this link is not available")

var (
	ErrCodeRequired = errors.New("a confirmation code is required")
	ErrCodeInvalid  = errors.New("the confirmation code is wrong or expired")
)

// Mailer sends one-off messages (the confirmation code and the share notice).
type Mailer interface {
	HasMail(ctx context.Context) bool
	SendDirectMail(ctx context.Context, to, subject, body string) error
}

func (s *Service) SetMailer(m Mailer) { s.mailer = m }

func hashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

func hashCode(shareID, code string) string {
	h := sha256.Sum256([]byte("fdcode:" + shareID + ":" + code))
	return hex.EncodeToString(h[:])
}

type ShareRequest struct {
	JobID          string
	CreatedBy      string
	TTL            time.Duration
	MaxDownloads   int
	RecipientEmail string
	PublicURL      string // base, e.g. https://findiff.example.com
}

type ShareCreated struct {
	Share  store.DumpShare `json:"share"`
	URL    string          `json:"url"`
	Token  string          `json:"token"` // shown once; only its hash is stored
	Mailed bool            `json:"mailed"`
}

// CreateShare makes a download link. With a recipient email, the link alone is
// not enough: the recipient must also enter a code mailed to that address.
func (s *Service) CreateShare(ctx context.Context, req ShareRequest) (*ShareCreated, error) {
	job, err := s.store.GetDumpJob(ctx, req.JobID)
	if err != nil {
		return nil, err
	}
	if job == nil || job.FileName == "" || job.Status != store.DumpSucceeded {
		return nil, errors.New("only a finished dump with a file can be shared")
	}
	ttl := req.TTL
	if ttl <= 0 {
		ttl = DefaultShareTTL
	}
	if ttl > MaxShareTTL {
		return nil, fmt.Errorf("a link can last at most %d days", int(MaxShareTTL.Hours()/24))
	}
	maxDl := req.MaxDownloads
	if maxDl <= 0 {
		maxDl = 1
	}
	if maxDl > MaxShareDownload {
		return nil, fmt.Errorf("a link allows at most %d downloads", MaxShareDownload)
	}
	recipient := strings.TrimSpace(req.RecipientEmail)
	if recipient != "" {
		a, err := mail.ParseAddress(recipient)
		if err != nil {
			return nil, errors.New("recipient is not a valid email address")
		}
		recipient = a.Address
		if s.mailer == nil || !s.mailer.HasMail(ctx) {
			return nil, errors.New("sending to a recipient needs an enabled SMTP channel (Settings → Notification channels)")
		}
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().UTC().Add(ttl)
	id, err := s.store.CreateDumpShare(ctx, store.DumpShare{
		JobID: job.ID, TokenHash: hashToken(token), RecipientEmail: recipient,
		ExpiresAt: expires, MaxDownloads: maxDl, CreatedBy: req.CreatedBy,
	})
	if err != nil {
		return nil, err
	}
	sh, _ := s.store.GetDumpShare(ctx, id)
	out := &ShareCreated{Share: *sh, Token: token, URL: strings.TrimRight(req.PublicURL, "/") + "/shared/" + token}

	if recipient != "" {
		body := fmt.Sprintf("%s shared a database dump with you (%s, %s).\n\nOpen this link, then request a confirmation code to download it:\n%s\n\nThe link expires on %s and allows %d download(s).\nIf you were not expecting this, ignore this message.\n",
			req.CreatedBy, job.DatabaseName, job.EngineType, out.URL, expires.Format(time.RFC1123), maxDl)
		if err := s.mailer.SendDirectMail(ctx, recipient, "A FinDiff dump was shared with you", body); err != nil {
			// A link nobody can receive is worse than an error: remove it.
			_ = s.store.RevokeDumpShare(ctx, id)
			return nil, fmt.Errorf("could not email the recipient: %w", err)
		}
		out.Mailed = true
	}
	return out, nil
}

func (s *Service) shareByToken(ctx context.Context, token string) (*store.DumpShare, error) {
	if token == "" || len(token) > 128 {
		return nil, ErrShareUnavailable
	}
	sh, err := s.store.GetDumpShareByTokenHash(ctx, hashToken(token))
	if err != nil {
		return nil, err
	}
	if sh == nil || sh.RevokedAt != nil || !sh.ExpiresAt.After(time.Now()) || sh.Downloads >= sh.MaxDownloads {
		return nil, ErrShareUnavailable
	}
	return sh, nil
}

type SharePublicInfo struct {
	DatabaseName  string    `json:"database_name"`
	EngineType    string    `json:"engine_type"`
	Tables        int       `json:"tables"`
	Rows          int64     `json:"rows"`
	ExpiresAt     time.Time `json:"expires_at"`
	DownloadsLeft int       `json:"downloads_left"`
	NeedsCode     bool      `json:"needs_code"`
}

// ShareInfo is what a link visitor may see before downloading.
func (s *Service) ShareInfo(ctx context.Context, token string) (*SharePublicInfo, error) {
	sh, err := s.shareByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	job, err := s.store.GetDumpJob(ctx, sh.JobID)
	if err != nil || job == nil || job.FileName == "" {
		return nil, ErrShareUnavailable
	}
	return &SharePublicInfo{
		DatabaseName: job.DatabaseName, EngineType: job.EngineType, Tables: job.TablesTotal, Rows: job.RowsDone,
		ExpiresAt: sh.ExpiresAt, DownloadsLeft: sh.MaxDownloads - sh.Downloads, NeedsCode: sh.RecipientEmail != "",
	}, nil
}

// SendShareCode mails a fresh one-time code to the share's recipient.
func (s *Service) SendShareCode(ctx context.Context, token string) error {
	sh, err := s.shareByToken(ctx, token)
	if err != nil {
		return err
	}
	if sh.RecipientEmail == "" {
		return errors.New("this link does not use a confirmation code")
	}
	if sh.CodeExpiresAt != nil && time.Until(*sh.CodeExpiresAt) > codeTTL-codeResendGap {
		return errors.New("a code was just sent; wait a minute before requesting another")
	}
	if s.mailer == nil {
		return errors.New("email is not configured")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	if err := s.store.SetDumpShareCode(ctx, sh.ID, hashCode(sh.ID, code), time.Now().Add(codeTTL)); err != nil {
		return err
	}
	body := fmt.Sprintf("Your FinDiff download confirmation code is %s\n\nIt expires in %d minutes and works once. If you did not ask for it, ignore this message.\n", code, int(codeTTL.Minutes()))
	if err := s.mailer.SendDirectMail(ctx, sh.RecipientEmail, "Your FinDiff confirmation code", body); err != nil {
		_ = s.store.ClearDumpShareCode(ctx, sh.ID)
		return fmt.Errorf("could not send the code: %w", err)
	}
	return nil
}

// AuthorizeShareDownload checks the link (and the code when the share has a
// recipient) and, only if everything passes, consumes one download atomically.
func (s *Service) AuthorizeShareDownload(ctx context.Context, token, code string) (*store.DumpShare, error) {
	sh, err := s.shareByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	if sh.RecipientEmail != "" {
		code = strings.TrimSpace(code)
		if code == "" {
			return nil, ErrCodeRequired
		}
		if sh.CodeHash == "" || sh.CodeExpiresAt == nil || !sh.CodeExpiresAt.After(time.Now()) {
			return nil, ErrCodeInvalid
		}
		// Count the attempt before comparing, so guessing cannot outrun the limit.
		attempts, err := s.store.BumpDumpShareCodeAttempts(ctx, sh.ID)
		if err != nil {
			return nil, err
		}
		if attempts > linkMaxAttempt {
			return nil, ErrShareUnavailable
		}
		if subtle.ConstantTimeCompare([]byte(hashCode(sh.ID, code)), []byte(sh.CodeHash)) != 1 {
			// A six-digit code only protects the dump if guessing ends somewhere: asking
			// for a new code again and again must not give unlimited tries.
			if attempts >= linkMaxAttempt {
				_ = s.store.RevokeDumpShare(ctx, sh.ID)
			} else if attempts%codeMaxAttempt == 0 {
				_ = s.store.BurnDumpShareCode(ctx, sh.ID)
			}
			return nil, ErrCodeInvalid
		}
		if ok, err := s.store.AcceptDumpShareCode(ctx, sh.ID, sh.CodeHash); err != nil {
			return nil, err
		} else if !ok {
			return nil, ErrCodeInvalid
		}
	}
	ok, err := s.store.ConsumeDumpShareDownload(ctx, sh.ID, time.Now())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrShareUnavailable
	}
	return sh, nil
}

// ---- single-use download tickets -------------------------------------------
//
// A browser should download a (possibly large) file natively, not through
// fetch into memory, but a native download cannot show an "incorrect code"
// error nicely. So the page first authorizes with fetch (code checked, one
// download consumed) and gets a ticket, then navigates to the file URL with it.

const ticketTTL = 2 * time.Minute

type ticket struct {
	jobID, shareID string
	expires        time.Time
}

// IssueDownloadTicket is called after AuthorizeShareDownload succeeded.
func (s *Service) IssueDownloadTicket(shareID, jobID string) (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tickets == nil {
		s.tickets = map[string]ticket{}
	}
	for k, t := range s.tickets { // drop expired ones so the map cannot grow without bound
		if now.After(t.expires) {
			delete(s.tickets, k)
		}
	}
	s.tickets[id] = ticket{jobID: jobID, shareID: shareID, expires: now.Add(ticketTTL)}
	return id, nil
}

// RedeemDownloadTicket returns the job to stream. A ticket works once, and only for its own share.
func (s *Service) RedeemDownloadTicket(token, id string) (string, string, bool) {
	sh, err := s.store.GetDumpShareByTokenHash(context.Background(), hashToken(token))
	if err != nil || sh == nil {
		return "", "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tickets[id]
	if !ok {
		return "", "", false
	}
	delete(s.tickets, id)
	if time.Now().After(t.expires) || t.shareID != sh.ID {
		return "", "", false
	}
	return t.jobID, t.shareID, true
}
