// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode"

	"github.com/networkini/findiff/backend/internal/store"
)

var (
	ErrNotFound       = errors.New("request not found")
	ErrAlreadyDecided = errors.New("this request was already decided or withdrawn")
	ErrOwnRequest     = errors.New("you cannot approve your own request: ask another administrator")
)

type RequestInput struct {
	JobID          string
	RequestedBy    string
	Reason         string
	TTLHours       int
	MaxDownloads   int
	RecipientEmail string
}

// Shareable is the metadata an editor may see about a dump they could ask to have shared.
// It carries no logs, no file name and no way to download.
type Shareable struct {
	JobID        string    `json:"job_id"`
	DatabaseName string    `json:"database_name"`
	EngineType   string    `json:"engine_type"`
	Kind         string    `json:"kind"`
	Tables       int       `json:"tables"`
	Rows         int64     `json:"rows"`
	Bytes        int64     `json:"bytes"`
	CreatedAt    time.Time `json:"created_at"`
	Anonymized   bool      `json:"anonymized"`
}

func (s *Service) ListShareable(ctx context.Context) ([]Shareable, error) {
	jobs, err := s.store.ListDumpJobs(ctx, "", "", "", 200)
	if err != nil {
		return nil, err
	}
	out := make([]Shareable, 0)
	for _, j := range jobs {
		if (j.Kind == store.DumpKindExport || j.Kind == store.DumpKindUpload) && j.Status == store.DumpSucceeded && j.FileName != "" {
			out = append(out, Shareable{JobID: j.ID, DatabaseName: j.DatabaseName, EngineType: j.EngineType, Kind: j.Kind, Tables: j.TablesTotal, Rows: j.RowsDone, Bytes: j.FileBytes, CreatedAt: j.CreatedAt, Anonymized: IsAnonymized(j.OptionsJSON)})
		}
	}
	return out, nil
}

// validateShareParams applies the same limits CreateShare enforces, so a request cannot ask for
// something an admin could not grant.
func validateShareParams(ttlHours, maxDownloads int) error {
	if ttlHours <= 0 || time.Duration(ttlHours)*time.Hour > MaxShareTTL {
		return fmt.Errorf("the link can last between 1 hour and %d days", int(MaxShareTTL.Hours()/24))
	}
	if maxDownloads <= 0 || maxDownloads > MaxShareDownload {
		return fmt.Errorf("downloads allowed must be between 1 and %d", MaxShareDownload)
	}
	return nil
}

// errPlainAddress: the approver decides on the text they see, so it must be exactly the address the
// link is mailed to, without a display name or a comment that could name somebody else.
var errPlainAddress = errors.New("the recipient must be one plain email address, such as name@example.com")

func checkPlainAddress(email string) error {
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email || strings.ContainsFunc(email, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return errPlainAddress
	}
	return nil
}

func (s *Service) RequestShare(ctx context.Context, in RequestInput) (string, error) {
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" {
		return "", errors.New("say why the dump is needed: the approver reads this")
	}
	if len(in.Reason) > 500 {
		return "", errors.New("the reason is limited to 500 characters")
	}
	if in.TTLHours == 0 {
		in.TTLHours = 24
	}
	if in.MaxDownloads == 0 {
		in.MaxDownloads = 1
	}
	if err := validateShareParams(in.TTLHours, in.MaxDownloads); err != nil {
		return "", err
	}
	job, err := s.store.GetDumpJob(ctx, in.JobID)
	if err != nil {
		return "", err
	}
	if job == nil || job.FileName == "" || job.Status != store.DumpSucceeded {
		return "", errors.New("only a finished dump with a file can be shared")
	}
	email := strings.TrimSpace(in.RecipientEmail)
	if email != "" {
		if err := checkPlainAddress(email); err != nil {
			return "", err
		}
		if s.mailer == nil || !s.mailer.HasMail(ctx) {
			return "", errors.New("sending to a recipient needs an enabled SMTP channel")
		}
	}
	return s.store.CreateShareRequest(ctx, store.ShareRequest{JobID: job.ID, RequestedBy: in.RequestedBy, Reason: in.Reason, TTLHours: in.TTLHours, MaxDownloads: in.MaxDownloads, RecipientEmail: email})
}

// ApproveRequest creates the share the request asked for. The approver may tighten the terms
// (shorter lifetime, fewer downloads) but never loosen them. If the request has a recipient the
// link is mailed to them (behind the usual emailed code); otherwise it is sealed for the requester
// to reveal once, and the approver never sees it.
func (s *Service) ApproveRequest(ctx context.Context, id, approver, note, publicURL string, ttlHours, maxDownloads int) (*store.ShareRequest, error) {
	req, err := s.store.GetShareRequest(ctx, id)
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, ErrNotFound
	}
	if req.Status != store.RequestPending {
		return nil, ErrAlreadyDecided
	}
	if strings.EqualFold(req.RequestedBy, approver) {
		return nil, ErrOwnRequest
	}
	if req.RecipientEmail != "" { // a request from before the check
		if err := checkPlainAddress(req.RecipientEmail); err != nil {
			return nil, fmt.Errorf("reject this request and ask for a new one: %w", err)
		}
	}
	ttl, dl := req.TTLHours, req.MaxDownloads
	if ttlHours > 0 {
		if ttlHours > req.TTLHours {
			return nil, errors.New("an approval can shorten the requested lifetime, not extend it")
		}
		ttl = ttlHours
	}
	if maxDownloads > 0 {
		if maxDownloads > req.MaxDownloads {
			return nil, errors.New("an approval can lower the requested download count, not raise it")
		}
		dl = maxDownloads
	}

	created, err := s.CreateShare(ctx, ShareRequest{
		JobID: req.JobID, CreatedBy: req.RequestedBy + " (approved by " + approver + ")",
		TTL: time.Duration(ttl) * time.Hour, MaxDownloads: dl, RecipientEmail: req.RecipientEmail, PublicURL: publicURL,
	})
	if err != nil {
		return nil, err
	}
	sealed := ""
	if req.RecipientEmail == "" {
		if sealed, err = s.box.Encrypt(created.URL); err != nil {
			_ = s.store.RevokeDumpShare(ctx, created.Share.ID)
			return nil, err
		}
	}
	won, err := s.store.DecideShareRequest(ctx, id, store.RequestApproved, approver, strings.TrimSpace(note), created.Share.ID, sealed)
	if err != nil || !won {
		// Another admin decided first: the link we just made must not outlive that.
		_ = s.store.RevokeDumpShare(ctx, created.Share.ID)
		if err != nil {
			return nil, err
		}
		return nil, ErrAlreadyDecided
	}
	return s.store.GetShareRequest(ctx, id)
}

func (s *Service) RejectRequest(ctx context.Context, id, approver, note string) error {
	req, err := s.store.GetShareRequest(ctx, id)
	if err != nil {
		return err
	}
	if req == nil {
		return ErrNotFound
	}
	if strings.EqualFold(req.RequestedBy, approver) {
		return ErrOwnRequest
	}
	won, err := s.store.DecideShareRequest(ctx, id, store.RequestRejected, approver, strings.TrimSpace(note), "", "")
	if err != nil {
		return err
	}
	if !won {
		return ErrAlreadyDecided
	}
	return nil
}

func (s *Service) CancelRequest(ctx context.Context, id, requester string) error {
	ok, err := s.store.CancelShareRequest(ctx, id, requester)
	if err != nil {
		return err
	}
	if !ok {
		return ErrAlreadyDecided
	}
	return nil
}

// RevealLink hands the requester their approved link once.
func (s *Service) RevealLink(ctx context.Context, id, requester string) (string, error) {
	enc, ok, err := s.store.TakeShareRequestLink(ctx, id, requester)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("there is no link to show: it was already shown, was emailed to the recipient, or the request is not approved")
	}
	return s.box.Decrypt(enc)
}

// IsAnonymized reads a job's stored options: true when its dump was exported with anonymisation.
func IsAnonymized(optionsJSON string) bool {
	var o ExportOptions
	return json.Unmarshal([]byte(optionsJSON), &o) == nil && o.Anonymize != nil
}
