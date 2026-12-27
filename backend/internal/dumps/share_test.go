// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

type fakeMailer struct {
	has  bool
	fail bool
	sent []struct{ to, subject, body string }
}

func (m *fakeMailer) HasMail(context.Context) bool { return m.has }
func (m *fakeMailer) SendDirectMail(_ context.Context, to, subject, body string) error {
	if m.fail {
		return errors.New("smtp down")
	}
	m.sent = append(m.sent, struct{ to, subject, body string }{to, subject, body})
	return nil
}

var codeRe = regexp.MustCompile(`\b(\d{6})\b`)

func (m *fakeMailer) lastCode(t *testing.T) string {
	t.Helper()
	for i := len(m.sent) - 1; i >= 0; i-- {
		if c := codeRe.FindString(m.sent[i].body); c != "" && strings.Contains(m.sent[i].subject, "code") {
			return c
		}
	}
	t.Fatal("no code mail was sent")
	return ""
}

func exportedJob(t *testing.T, e *env) *store.DumpJob {
	srcID, path := e.sqliteDB("src", true, false)
	seed(t, path, 5, 5)
	return e.export(srcID)
}

func TestShareWithoutRecipientIsSingleUseByDefault(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	sc, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, CreatedBy: "admin", PublicURL: "https://fd.example/"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sc.URL, "https://fd.example/shared/") || len(sc.Token) < 40 {
		t.Fatalf("url %q token %q", sc.URL, sc.Token)
	}
	// the token itself is never stored, only its hash
	all, _ := e.st.ListDumpShares(e.ctx, job.ID)
	if len(all) != 1 || all[0].TokenHash == sc.Token || all[0].TokenHash != hashToken(sc.Token) {
		t.Fatalf("stored: %+v", all)
	}

	info, err := e.svc.ShareInfo(e.ctx, sc.Token)
	if err != nil || info.NeedsCode || info.DownloadsLeft != 1 || info.DatabaseName != "src" {
		t.Fatalf("info %+v err %v", info, err)
	}
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, ""); !errors.Is(err, ErrShareUnavailable) {
		t.Fatalf("second download allowed: %v", err)
	}
	if _, err := e.svc.ShareInfo(e.ctx, sc.Token); !errors.Is(err, ErrShareUnavailable) {
		t.Fatal("an exhausted link still shows info")
	}
}

func TestShareUnavailableReasonsAreIndistinguishable(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	revoked, _ := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, MaxDownloads: 5})
	e.st.RevokeDumpShare(e.ctx, revoked.Share.ID)
	expired, _ := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, MaxDownloads: 5, TTL: time.Hour})
	e.st.DB().Exec(`update dump_shares set expires_at = ? where id = ?`, time.Now().Add(-time.Minute).UTC(), expired.Share.ID)

	for name, tok := range map[string]string{"revoked": revoked.Token, "expired": expired.Token, "unknown": "A" + strings.Repeat("b", 42), "empty": "", "huge": strings.Repeat("x", 500)} {
		if _, err := e.svc.AuthorizeShareDownload(e.ctx, tok, ""); err != ErrShareUnavailable {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}

func TestShareLimits(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	if _, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, TTL: 8 * 24 * time.Hour}); err == nil {
		t.Fatal("ttl beyond the cap accepted")
	}
	if _, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, MaxDownloads: 1000}); err == nil {
		t.Fatal("download count beyond the cap accepted")
	}
	// only finished dumps with a file can be shared
	imp, _ := e.st.CreateDumpJob(e.ctx, store.DumpJob{Kind: store.DumpKindImport, Status: store.DumpSucceeded})
	if _, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: imp}); err == nil {
		t.Fatal("an import job (no file) was shareable")
	}
	if _, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: "nope"}); err == nil {
		t.Fatal("unknown job was shareable")
	}
}

func TestShareWithRecipientNeedsMailedCode(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)

	// no SMTP configured: refuse rather than create a link nobody can use safely
	if _, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, RecipientEmail: "bob@example.com"}); err == nil {
		t.Fatal("recipient accepted without a mailer")
	}
	m := &fakeMailer{has: true}
	e.svc.SetMailer(m)
	if _, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, RecipientEmail: "not an email"}); err == nil {
		t.Fatal("invalid address accepted")
	}

	sc, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, CreatedBy: "alice", RecipientEmail: "Bob <bob@example.com>", PublicURL: "https://fd.example"})
	if err != nil {
		t.Fatal(err)
	}
	if !sc.Mailed || len(m.sent) != 1 || m.sent[0].to != "bob@example.com" || !strings.Contains(m.sent[0].body, sc.URL) {
		t.Fatalf("link mail: %+v", m.sent)
	}
	if codeRe.MatchString(strings.ReplaceAll(m.sent[0].body, sc.URL, "")) && strings.Contains(m.sent[0].subject, "code") {
		t.Fatal("the link mail must not carry the code")
	}

	info, _ := e.svc.ShareInfo(e.ctx, sc.Token)
	if !info.NeedsCode {
		t.Fatal("share should require a code")
	}
	// the link alone is not enough
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, ""); !errors.Is(err, ErrCodeRequired) {
		t.Fatalf("no code: %v", err)
	}
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, "123456"); !errors.Is(err, ErrCodeInvalid) {
		t.Fatalf("code never requested: %v", err)
	}

	if err := e.svc.SendShareCode(e.ctx, sc.Token); err != nil {
		t.Fatal(err)
	}
	code := m.lastCode(t)
	if m.sent[len(m.sent)-1].to != "bob@example.com" {
		t.Fatal("code went to the wrong address")
	}
	// a second request right away is throttled
	if err := e.svc.SendShareCode(e.ctx, sc.Token); err == nil {
		t.Fatal("code resend was not throttled")
	}

	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, wrong); !errors.Is(err, ErrCodeInvalid) {
		t.Fatalf("wrong code: %v", err)
	}
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, code); err != nil {
		t.Fatalf("right code refused: %v", err)
	}
	// the code is one-time, and the download budget (1) is spent
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, code); err == nil {
		t.Fatal("code or link reused")
	}
}

func TestCodeIsBurnedAfterTooManyWrongGuesses(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	m := &fakeMailer{has: true}
	e.svc.SetMailer(m)
	sc, _ := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, RecipientEmail: "bob@example.com", MaxDownloads: 5})
	e.svc.SendShareCode(e.ctx, sc.Token)
	code := m.lastCode(t)

	wrong := "111111"
	if code == wrong {
		wrong = "222222"
	}
	for i := 0; i < codeMaxAttempt; i++ {
		if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, wrong); !errors.Is(err, ErrCodeInvalid) {
			t.Fatalf("guess %d: %v", i, err)
		}
	}
	// even the correct code no longer works: brute force cannot win by persistence
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, code); !errors.Is(err, ErrCodeInvalid) {
		t.Fatalf("burned code still accepted: %v", err)
	}
}

func TestExpiredCodeIsRejected(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	m := &fakeMailer{has: true}
	e.svc.SetMailer(m)
	sc, _ := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, RecipientEmail: "bob@example.com"})
	e.svc.SendShareCode(e.ctx, sc.Token)
	code := m.lastCode(t)
	e.st.DB().Exec(`update dump_shares set code_expires_at = ? where id = ?`, time.Now().Add(-time.Second).UTC(), sc.Share.ID)
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, code); !errors.Is(err, ErrCodeInvalid) {
		t.Fatalf("expired code accepted: %v", err)
	}
}

func TestShareIsRevokedWhenTheMailCannotBeSent(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	e.svc.SetMailer(&fakeMailer{has: true, fail: true})
	if _, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, RecipientEmail: "bob@example.com"}); err == nil {
		t.Fatal("expected an error")
	}
	shares, _ := e.st.ListDumpShares(e.ctx, job.ID)
	if len(shares) != 1 || shares[0].RevokedAt == nil {
		t.Fatalf("an unreachable share must be revoked, got %+v", shares)
	}
}

func TestDownloadTicketIsSingleUseExpiringAndShareBound(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	a, _ := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, MaxDownloads: 5})
	b, _ := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, MaxDownloads: 5})

	tk, err := e.svc.IssueDownloadTicket(a.Share.ID, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	// a ticket issued for share A is useless on share B's URL
	if _, _, ok := e.svc.RedeemDownloadTicket(b.Token, tk); ok {
		t.Fatal("ticket redeemed against a different share")
	}
	// ...and that failed attempt must not have burned it for its rightful owner? It is consumed: stricter is fine.
	tk2, _ := e.svc.IssueDownloadTicket(a.Share.ID, job.ID)
	if got, _, ok := e.svc.RedeemDownloadTicket(a.Token, tk2); !ok || got != job.ID {
		t.Fatalf("valid ticket refused")
	}
	if _, _, ok := e.svc.RedeemDownloadTicket(a.Token, tk2); ok {
		t.Fatal("ticket worked twice")
	}
	tk3, _ := e.svc.IssueDownloadTicket(a.Share.ID, job.ID)
	e.svc.mu.Lock()
	t3 := e.svc.tickets[tk3]
	t3.expires = time.Now().Add(-time.Second)
	e.svc.tickets[tk3] = t3
	e.svc.mu.Unlock()
	if _, _, ok := e.svc.RedeemDownloadTicket(a.Token, tk3); ok {
		t.Fatal("expired ticket accepted")
	}
	if _, _, ok := e.svc.RedeemDownloadTicket(a.Token, "garbage"); ok {
		t.Fatal("garbage ticket accepted")
	}
}

func TestNewCodesDoNotBuyNewGuesses(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	m := &fakeMailer{has: true}
	e.svc.SetMailer(m)
	sc, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, RecipientEmail: "bob@example.com", PublicURL: "https://fd.example"})
	if err != nil {
		t.Fatal(err)
	}
	guess := func(n int) {
		t.Helper()
		wrong := "000000"
		if m.lastCode(t) == wrong {
			wrong = "111111"
		}
		for i := 0; i < n; i++ {
			if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, wrong); !errors.Is(err, ErrCodeInvalid) {
				t.Fatalf("wrong guess: %v", err)
			}
		}
	}
	if err := e.svc.SendShareCode(e.ctx, sc.Token); err != nil {
		t.Fatal(err)
	}
	guess(codeMaxAttempt)
	// burning a code must not lift the wait before the next one
	if err := e.svc.SendShareCode(e.ctx, sc.Token); err == nil {
		t.Fatal("a new code could be requested right after burning one")
	}
	e.st.DB().Exec(`update dump_shares set code_expires_at = ? where id = ?`, time.Now().Add(-time.Second).UTC(), sc.Share.ID)
	if err := e.svc.SendShareCode(e.ctx, sc.Token); err != nil {
		t.Fatal(err)
	}
	guess(linkMaxAttempt - codeMaxAttempt)
	// the link is dead now, even with the right code
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, m.lastCode(t)); !errors.Is(err, ErrShareUnavailable) {
		t.Fatalf("link survived %d wrong guesses: %v", linkMaxAttempt, err)
	}
}

func TestCorrectCodesDoNotWearOutALink(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	m := &fakeMailer{has: true}
	e.svc.SetMailer(m)
	sc, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, MaxDownloads: MaxShareDownload, RecipientEmail: "bob@example.com", PublicURL: "https://fd.example"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxShareDownload; i++ {
		if err := e.svc.SendShareCode(e.ctx, sc.Token); err != nil {
			t.Fatalf("code %d: %v", i, err)
		}
		if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, m.lastCode(t)); err != nil {
			t.Fatalf("download %d: %v", i, err)
		}
	}
}

func TestOneMailedCodeGivesOneDownload(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	m := &fakeMailer{has: true}
	e.svc.SetMailer(m)
	for round := 0; round < 5; round++ { // the requests must meet at the right moment
		sc, err := e.svc.CreateShare(e.ctx, ShareRequest{JobID: job.ID, RecipientEmail: "bob@example.com", MaxDownloads: 10})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.svc.SendShareCode(e.ctx, sc.Token); err != nil {
			t.Fatal(err)
		}
		code := m.lastCode(t)
		var ok atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := e.svc.AuthorizeShareDownload(e.ctx, sc.Token, code); err == nil {
					ok.Add(1)
				}
			}()
		}
		wg.Wait()
		if ok.Load() != 1 {
			t.Fatalf("one code gave %d downloads", ok.Load())
		}
	}
}
