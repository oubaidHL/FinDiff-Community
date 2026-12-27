// SPDX-License-Identifier: AGPL-3.0-only

package reportsched

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/store"
)

type fakeMailer struct {
	has  bool
	fail error
	sent []sentMail
}
type sentMail struct {
	to                []string
	subject, filename string
	pdf               []byte
}

func (m *fakeMailer) HasMail(context.Context) bool { return m.has }
func (m *fakeMailer) SendMailWithAttachment(_ context.Context, to []string, subject, body, filename, ct string, data []byte) error {
	if m.fail != nil {
		return m.fail
	}
	m.sent = append(m.sent, sentMail{to, subject, filename, data})
	return nil
}

func setup(t *testing.T) (*Service, *store.Store, *fakeMailer, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	db, _ := st.CreateMonitoredDatabase(context.Background(), store.MonitoredDatabase{Name: "core", EngineType: "sqlite", ConnectionStringEncrypted: "x"})
	m := &fakeMailer{has: true}
	return New(st, m), st, m, db
}

func newSchedule(t *testing.T, s *Service, st *store.Store, db string, freq string) string {
	t.Helper()
	sc := store.ReportSchedule{Name: "weekly audit", DatabaseID: db, Frequency: freq, Weekday: 1, DayOfMonth: 1, HourUTC: 6, Recipients: []string{"Auditor <aud@x.local>", "aud@x.local", "cfo@x.local"}, Enabled: true}
	rec, err := s.Validate(context.Background(), sc)
	if err != nil {
		t.Fatal(err)
	}
	sc.Recipients = rec
	sc.NextRunAt = time.Now().Add(-time.Minute)
	id, err := st.CreateReportSchedule(context.Background(), sc)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestValidateNormalisesAndRejects(t *testing.T) {
	s, _, m, db := setup(t)
	ctx := context.Background()
	rec, err := s.Validate(ctx, store.ReportSchedule{Name: "x", DatabaseID: db, Frequency: Weekly, Weekday: 1, Recipients: []string{"A <a@x.local>", "a@x.local", "b@x.local"}})
	if err != nil || len(rec) != 2 || rec[0] != "a@x.local" {
		t.Fatalf("recipients %v err %v", rec, err)
	}
	bad := map[string]store.ReportSchedule{
		"no name":       {DatabaseID: db, Frequency: Weekly, Recipients: []string{"a@x.local"}},
		"bad email":     {Name: "x", DatabaseID: db, Frequency: Weekly, Recipients: []string{"not-an-email"}},
		"no recipients": {Name: "x", DatabaseID: db, Frequency: Weekly},
		"bad frequency": {Name: "x", DatabaseID: db, Frequency: "daily", Recipients: []string{"a@x.local"}},
		"unknown db":    {Name: "x", DatabaseID: "zzz", Frequency: Weekly, Recipients: []string{"a@x.local"}},
		"too many":      {Name: "x", DatabaseID: db, Frequency: Weekly, Recipients: make([]string, 21)},
	}
	for name, sc := range bad {
		if _, err := s.Validate(ctx, sc); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	m.has = false
	if _, err := s.Validate(ctx, store.ReportSchedule{Name: "x", DatabaseID: db, Frequency: Weekly, Recipients: []string{"a@x.local"}}); err == nil || !strings.Contains(err.Error(), "SMTP") {
		t.Fatalf("no SMTP channel should be reported clearly, got %v", err)
	}
}

func TestRunDueSendsReportForThePreviousPeriodAndAdvances(t *testing.T) {
	s, st, m, db := setup(t)
	ctx := context.Background()
	id := newSchedule(t, s, st, db, Weekly)
	before, _ := st.GetReportSchedule(ctx, id)

	s.RunDue(ctx, time.Now())
	if len(m.sent) != 1 {
		t.Fatalf("sent %d", len(m.sent))
	}
	got := m.sent[0]
	if len(got.to) != 2 || !strings.HasPrefix(string(got.pdf), "%PDF") || !strings.HasSuffix(got.filename, ".pdf") || !strings.Contains(got.subject, "core") {
		t.Fatalf("mail %+v", got)
	}
	after, _ := st.GetReportSchedule(ctx, id)
	if after.LastStatus != "OK" || after.LastPeriod == "" || !after.NextRunAt.After(time.Now()) || !after.NextRunAt.After(before.NextRunAt) {
		t.Fatalf("state %+v", after)
	}
	// not due any more: a second tick sends nothing
	s.RunDue(ctx, time.Now())
	if len(m.sent) != 1 {
		t.Fatalf("sent again: %d", len(m.sent))
	}
}

func TestFailureIsRecordedAndDoesNotRefireEveryMinute(t *testing.T) {
	s, st, m, db := setup(t)
	ctx := context.Background()
	id := newSchedule(t, s, st, db, Monthly)
	m.fail = errors.New("smtp down")
	s.RunDue(ctx, time.Now())
	sc, _ := st.GetReportSchedule(ctx, id)
	if sc.LastStatus != "ERROR" || !strings.Contains(sc.LastError, "smtp down") {
		t.Fatalf("state %+v", sc)
	}
	if !sc.NextRunAt.After(time.Now()) {
		t.Fatal("a failed run must still advance to the next period")
	}
	m.fail = nil
	s.RunDue(ctx, time.Now())
	if len(m.sent) != 0 {
		t.Fatal("retried immediately")
	}
}

func TestDisabledScheduleDoesNotRunAndRunNowDoesNotMoveTheCadence(t *testing.T) {
	s, st, m, db := setup(t)
	ctx := context.Background()
	id := newSchedule(t, s, st, db, Weekly)
	sc, _ := st.GetReportSchedule(ctx, id)
	sc.Enabled = false
	st.UpdateReportSchedule(ctx, *sc)
	s.RunDue(ctx, time.Now())
	if len(m.sent) != 0 {
		t.Fatal("disabled schedule ran")
	}
	next := sc.NextRunAt
	if err := s.RunNow(ctx, id, time.Now()); err != nil || len(m.sent) != 1 {
		t.Fatalf("run now: %v sent=%d", err, len(m.sent))
	}
	after, _ := st.GetReportSchedule(ctx, id)
	if !after.NextRunAt.Equal(next) {
		t.Fatalf("run now moved next_run_at: %v -> %v", next, after.NextRunAt)
	}
}
