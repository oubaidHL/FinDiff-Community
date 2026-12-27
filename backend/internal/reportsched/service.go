// SPDX-License-Identifier: AGPL-3.0-only

// Package reportsched emails the compliance report on a schedule.
package reportsched

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/report"
	"github.com/networkini/findiff/backend/internal/store"
)

// Mailer sends the finished report.
type Mailer interface {
	HasMail(ctx context.Context) bool
	SendMailWithAttachment(ctx context.Context, to []string, subject, body, filename, contentType string, data []byte) error
}

type Service struct {
	store  *store.Store
	mailer Mailer
}

func New(s *store.Store, m Mailer) *Service { return &Service{store: s, mailer: m} }

// Validate checks a schedule before it is stored and returns its recipients, normalised.
func (s *Service) Validate(ctx context.Context, r store.ReportSchedule) ([]string, error) {
	if strings.TrimSpace(r.Name) == "" {
		return nil, errors.New("name is required")
	}
	if err := (Rule{Frequency: r.Frequency, Weekday: r.Weekday, DayOfMonth: r.DayOfMonth, HourUTC: r.HourUTC}).Validate(); err != nil {
		return nil, err
	}
	db, err := s.store.GetMonitoredDatabase(ctx, r.DatabaseID)
	if err != nil {
		return nil, err
	}
	if db == nil {
		return nil, errors.New("database not found")
	}
	if len(r.Recipients) == 0 || len(r.Recipients) > 20 {
		return nil, errors.New("give between 1 and 20 recipient email addresses")
	}
	out := make([]string, 0, len(r.Recipients))
	seen := map[string]bool{}
	for _, raw := range r.Recipients {
		a, err := mail.ParseAddress(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("%q is not a valid email address", raw)
		}
		if !seen[strings.ToLower(a.Address)] {
			seen[strings.ToLower(a.Address)] = true
			out = append(out, a.Address)
		}
	}
	if s.mailer == nil || !s.mailer.HasMail(ctx) {
		return nil, errors.New("reports are emailed: enable an SMTP channel first (Settings → Notification channels)")
	}
	return out, nil
}

func ruleOf(sc store.ReportSchedule) Rule {
	return Rule{Frequency: sc.Frequency, Weekday: sc.Weekday, DayOfMonth: sc.DayOfMonth, HourUTC: sc.HourUTC}
}

// FirstRun is when a new or edited schedule will next fire.
func FirstRun(sc store.ReportSchedule, now time.Time) time.Time { return NextRun(ruleOf(sc), now) }

// RunDue sends every report whose time has come. A failed send is recorded and
// the schedule moves on to its next period, so one bad run cannot make it fire
// every minute forever.
func (s *Service) RunDue(ctx context.Context, now time.Time) {
	due, err := s.store.ListDueReportSchedules(ctx, now)
	if err != nil {
		return
	}
	for _, sc := range due {
		// The report covers the period before the *scheduled* time, not the (possibly late) actual time.
		period, sendErr := s.deliver(ctx, sc, sc.NextRunAt)
		next := NextRun(ruleOf(sc), now)
		status, msg := "OK", ""
		if sendErr != nil {
			status, msg = "ERROR", sendErr.Error()
		}
		_ = s.store.RecordReportRun(ctx, sc.ID, status, msg, period, &next)
	}
}

// RunNow sends the report immediately for the period ending at `now`'s schedule
// slot, without touching the regular cadence.
func (s *Service) RunNow(ctx context.Context, id string, now time.Time) error {
	sc, err := s.store.GetReportSchedule(ctx, id)
	if err != nil {
		return err
	}
	if sc == nil {
		return errors.New("report schedule not found")
	}
	return s.send(ctx, *sc, now)
}

func (s *Service) send(ctx context.Context, sc store.ReportSchedule, runAt time.Time) error {
	period, err := s.deliver(ctx, sc, runAt)
	status, msg := "OK", ""
	if err != nil {
		status, msg = "ERROR", err.Error()
	}
	_ = s.store.RecordReportRun(ctx, sc.ID, status, msg, period, nil)
	return err
}

// deliver generates and emails the report; it records nothing.
func (s *Service) deliver(ctx context.Context, sc store.ReportSchedule, runAt time.Time) (string, error) {
	from, to := Period(sc.Frequency, runAt)
	period := from.Format("2006-01-02") + " → " + to.AddDate(0, 0, -1).Format("2006-01-02")
	if s.mailer == nil {
		return period, errors.New("mail is not configured")
	}
	db, err := s.store.GetMonitoredDatabase(ctx, sc.DatabaseID)
	if err != nil || db == nil {
		return period, errors.New("the monitored database no longer exists")
	}
	pdf, err := report.GenerateComplianceReport(ctx, s.store, report.ComplianceReportParams{DatabaseID: sc.DatabaseID, From: from, To: to})
	if err != nil {
		return period, fmt.Errorf("generating the report: %w", err)
	}
	subject := fmt.Sprintf("FinDiff compliance report — %s — %s", db.Name, period)
	body := fmt.Sprintf("Attached is the FinDiff compliance report for %q covering %s (UTC).\n\nIt lists every detected change in the period, including expected and unexpected ones. Sent by the schedule %q.\n", db.Name, period, sc.Name)
	name := fmt.Sprintf("findiff-compliance-%s-%s.pdf", from.Format("20060102"), to.AddDate(0, 0, -1).Format("20060102"))
	if err := s.mailer.SendMailWithAttachment(ctx, sc.Recipients, subject, body, name, "application/pdf", pdf); err != nil {
		return period, err
	}
	return period, nil
}
