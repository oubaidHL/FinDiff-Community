// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/networkini/findiff/backend/internal/store"
)

func newRequest(t *testing.T, e *env, jobID, by string) string {
	t.Helper()
	id, err := e.svc.RequestShare(e.ctx, RequestInput{JobID: jobID, RequestedBy: by, Reason: "audit evidence for ticket CHG-1"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRequestValidation(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	bad := map[string]RequestInput{
		"no reason":          {JobID: job.ID, RequestedBy: "ed"},
		"blank reason":       {JobID: job.ID, RequestedBy: "ed", Reason: "   "},
		"reason too long":    {JobID: job.ID, RequestedBy: "ed", Reason: strings.Repeat("x", 501)},
		"unknown job":        {JobID: "nope", RequestedBy: "ed", Reason: "r"},
		"lifetime too long":  {JobID: job.ID, RequestedBy: "ed", Reason: "r", TTLHours: 24 * 8},
		"too many downloads": {JobID: job.ID, RequestedBy: "ed", Reason: "r", MaxDownloads: 999},
		"negative lifetime":  {JobID: job.ID, RequestedBy: "ed", Reason: "r", TTLHours: -1},
		"recipient w/o smtp": {JobID: job.ID, RequestedBy: "ed", Reason: "r", RecipientEmail: "x@y.z"},
	}
	for name, in := range bad {
		if _, err := e.svc.RequestShare(e.ctx, in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// an import job (no file) cannot be requested
	imp, _ := e.st.CreateDumpJob(e.ctx, store.DumpJob{Kind: store.DumpKindImport, Status: store.DumpSucceeded})
	if _, err := e.svc.RequestShare(e.ctx, RequestInput{JobID: imp, RequestedBy: "ed", Reason: "r"}); err == nil {
		t.Error("a job without a file was requestable")
	}
	// defaults apply
	id := newRequest(t, e, job.ID, "ed")
	r, _ := e.st.GetShareRequest(e.ctx, id)
	if r.TTLHours != 24 || r.MaxDownloads != 1 || r.Status != store.RequestPending || r.DatabaseName != "src" {
		t.Fatalf("%+v", r)
	}
}

func TestApprovalCreatesTheShareAndOnlyTheRequesterGetsTheLink(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	id := newRequest(t, e, job.ID, "ed")

	req, err := e.svc.ApproveRequest(e.ctx, id, "admin", "ok for the audit", "https://fd.example", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != store.RequestApproved || req.DecidedBy != "admin" || req.ShareID == "" || !req.LinkAvailable {
		t.Fatalf("%+v", req)
	}
	shares, _ := e.st.ListDumpShares(e.ctx, job.ID)
	if len(shares) != 1 || !strings.Contains(shares[0].CreatedBy, "ed") || !strings.Contains(shares[0].CreatedBy, "approved by admin") {
		t.Fatalf("shares %+v", shares)
	}

	// nobody but the requester can reveal it, and the admin's own username does not work either
	for _, who := range []string{"admin", "other-editor", ""} {
		if _, err := e.svc.RevealLink(e.ctx, id, who); err == nil {
			t.Fatalf("%q revealed someone else's link", who)
		}
	}
	link, err := e.svc.RevealLink(e.ctx, id, "ed")
	if err != nil || !strings.HasPrefix(link, "https://fd.example/shared/") {
		t.Fatalf("link %q err %v", link, err)
	}
	// it works as a share link...
	token := strings.TrimPrefix(link, "https://fd.example/shared/")
	if _, err := e.svc.AuthorizeShareDownload(e.ctx, token, ""); err != nil {
		t.Fatalf("approved link does not work: %v", err)
	}
	// ...but is shown only once
	if _, err := e.svc.RevealLink(e.ctx, id, "ed"); err == nil {
		t.Fatal("the link was shown twice")
	}
	if r, _ := e.st.GetShareRequest(e.ctx, id); r.LinkAvailable {
		t.Fatal("the sealed link was not wiped")
	}
	// the sealed link is not stored in the clear
	var raw string
	e.st.DB().QueryRow(`select link_encrypted from dump_share_requests where id = ?`, id).Scan(&raw)
	if raw != "" {
		t.Fatalf("a wiped link left something behind: %q", raw)
	}
}

func TestSeparationOfDutiesAndDoubleDecision(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	id := newRequest(t, e, job.ID, "boss")
	if _, err := e.svc.ApproveRequest(e.ctx, id, "boss", "", "", 0, 0); !errors.Is(err, ErrOwnRequest) {
		t.Fatalf("self approval: %v", err)
	}
	if _, err := e.svc.ApproveRequest(e.ctx, id, "BOSS", "", "", 0, 0); !errors.Is(err, ErrOwnRequest) {
		t.Fatalf("self approval with different case: %v", err)
	}
	if err := e.svc.RejectRequest(e.ctx, id, "boss", "no"); !errors.Is(err, ErrOwnRequest) {
		t.Fatalf("self rejection: %v", err)
	}
	if shares, _ := e.st.ListDumpShares(e.ctx, job.ID); len(shares) != 0 {
		t.Fatal("a refused self-approval created a share")
	}
	if _, err := e.svc.ApproveRequest(e.ctx, id, "admin2", "", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ApproveRequest(e.ctx, id, "admin3", "", "", 0, 0); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("second approval: %v", err)
	}
	if err := e.svc.RejectRequest(e.ctx, id, "admin3", "late"); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("reject after approve: %v", err)
	}
	if err := e.svc.CancelRequest(e.ctx, id, "boss"); err == nil {
		t.Fatal("cancelled an already approved request")
	}
	if shares, _ := e.st.ListDumpShares(e.ctx, job.ID); len(shares) != 1 {
		t.Fatalf("%d shares after repeated approvals", len(shares))
	}
}

func TestConcurrentApprovalsMakeExactlyOneShare(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	id := newRequest(t, e, job.ID, "ed")
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := e.svc.ApproveRequest(e.ctx, id, "admin"+string(rune('a'+i)), "", "", 0, 0); err == nil {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if won != 1 {
		t.Fatalf("%d approvals succeeded", won)
	}
	shares, _ := e.st.ListDumpShares(e.ctx, job.ID)
	active := 0
	for _, s := range shares {
		if s.RevokedAt == nil {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("%d live shares (a losing approver left a link behind)", active)
	}
}

func TestApproverCanTightenButNotLoosen(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	id, _ := e.svc.RequestShare(e.ctx, RequestInput{JobID: job.ID, RequestedBy: "ed", Reason: "r", TTLHours: 48, MaxDownloads: 5})
	if _, err := e.svc.ApproveRequest(e.ctx, id, "admin", "", "", 72, 0); err == nil {
		t.Fatal("lifetime was extended")
	}
	if _, err := e.svc.ApproveRequest(e.ctx, id, "admin", "", "", 0, 6); err == nil {
		t.Fatal("download count was raised")
	}
	if r, _ := e.st.GetShareRequest(e.ctx, id); r.Status != store.RequestPending {
		t.Fatal("a refused approval changed the request")
	}
	if _, err := e.svc.ApproveRequest(e.ctx, id, "admin", "", "", 12, 2); err != nil {
		t.Fatal(err)
	}
	shares, _ := e.st.ListDumpShares(e.ctx, job.ID)
	if len(shares) != 1 || shares[0].MaxDownloads != 2 {
		t.Fatalf("%+v", shares)
	}
}

func TestRecipientRequestMailsTheRecipientAndSealsNothing(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	m := &fakeMailer{has: true}
	e.svc.SetMailer(m)
	id, err := e.svc.RequestShare(e.ctx, RequestInput{JobID: job.ID, RequestedBy: "ed", Reason: "for the regulator", RecipientEmail: "reg@x.local"})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 0 {
		t.Fatal("a mail went out before approval")
	}
	req, err := e.svc.ApproveRequest(e.ctx, id, "admin", "", "https://fd.example", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 1 || m.sent[0].to != "reg@x.local" || req.LinkAvailable {
		t.Fatalf("mails %+v link=%v", m.sent, req.LinkAvailable)
	}
	if _, err := e.svc.RevealLink(e.ctx, id, "ed"); err == nil {
		t.Fatal("the requester was handed a link that was meant for the recipient")
	}
	// a mail failure leaves the request pending and no live link
	e2 := newEnv(t)
	job2 := exportedJob(t, e2)
	m2 := &fakeMailer{has: true}
	e2.svc.SetMailer(m2)
	id2, _ := e2.svc.RequestShare(e2.ctx, RequestInput{JobID: job2.ID, RequestedBy: "ed", Reason: "r", RecipientEmail: "reg@x.local"})
	m2.fail = true
	if _, err := e2.svc.ApproveRequest(e2.ctx, id2, "admin", "", "", 0, 0); err == nil {
		t.Fatal("approval succeeded although the mail could not be sent")
	}
	if r, _ := e2.st.GetShareRequest(e2.ctx, id2); r.Status != store.RequestPending {
		t.Fatalf("status %s", r.Status)
	}
}

func TestRejectAndCancel(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	id := newRequest(t, e, job.ID, "ed")
	if err := e.svc.CancelRequest(e.ctx, id, "someone-else"); err == nil {
		t.Fatal("cancelled another user's request")
	}
	if err := e.svc.RejectRequest(e.ctx, id, "admin", "not needed"); err != nil {
		t.Fatal(err)
	}
	r, _ := e.st.GetShareRequest(e.ctx, id)
	if r.Status != store.RequestRejected || r.DecisionNote != "not needed" || r.DecidedBy != "admin" || r.ShareID != "" {
		t.Fatalf("%+v", r)
	}
	if _, err := e.svc.ApproveRequest(e.ctx, id, "admin", "", "", 0, 0); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("approve after reject: %v", err)
	}
	id2 := newRequest(t, e, job.ID, "ed")
	if err := e.svc.CancelRequest(e.ctx, id2, "ed"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ApproveRequest(e.ctx, id2, "admin", "", "", 0, 0); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("approve after cancel: %v", err)
	}
	if _, err := e.svc.ApproveRequest(e.ctx, "nope", "admin", "", "", 0, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown request: %v", err)
	}
}

func TestShareableHidesEverythingButMetadata(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	e.st.CreateDumpJob(e.ctx, store.DumpJob{Kind: store.DumpKindImport, Status: store.DumpSucceeded})
	e.st.CreateDumpJob(e.ctx, store.DumpJob{Kind: store.DumpKindExport, Status: store.DumpFailed})
	list, err := e.svc.ListShareable(e.ctx)
	if err != nil || len(list) != 1 || list[0].JobID != job.ID || list[0].DatabaseName != "src" || list[0].Rows == 0 {
		t.Fatalf("%+v %v", list, err)
	}
}

// What the approver reads must be the address the dump is mailed to.
func TestARequestNamesItsRealRecipient(t *testing.T) {
	e := newEnv(t)
	job := exportedJob(t, e)
	m := &fakeMailer{has: true}
	e.svc.SetMailer(m)
	for _, recipient := range []string{
		`"auditor@company.example" <other@elsewhere.example>`,
		`other@elsewhere.example (auditor@company.example)`,
		`<other@elsewhere.example>`,
		`"auditor@company.example "@elsewhere.example`,
		"other\u202e@elsewhere.example",
		`not an address`,
	} {
		if _, err := e.svc.RequestShare(e.ctx, RequestInput{JobID: job.ID, RequestedBy: "ed", Reason: "r", RecipientEmail: recipient}); !errors.Is(err, errPlainAddress) {
			t.Errorf("request with %q: %v", recipient, err)
		}
		// A request that was stored before the check.
		id, err := e.st.CreateShareRequest(e.ctx, store.ShareRequest{JobID: job.ID, RequestedBy: "ed", Reason: "r", TTLHours: 1, MaxDownloads: 1, RecipientEmail: recipient})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.ApproveRequest(e.ctx, id, "admin", "", "", 0, 0); !errors.Is(err, errPlainAddress) {
			t.Errorf("approval with %q: %v", recipient, err)
		}
	}
	if len(m.sent) != 0 {
		t.Errorf("mails went out: %+v", m.sent)
	}
	for _, recipient := range []string{" reg@x.local ", "rené.o'neil+dump@bücher.example"} {
		if _, err := e.svc.RequestShare(e.ctx, RequestInput{JobID: job.ID, RequestedBy: "ed", Reason: "r", RecipientEmail: recipient}); err != nil {
			t.Errorf("%q refused: %v", recipient, err)
		}
	}
}
