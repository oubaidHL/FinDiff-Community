// SPDX-License-Identifier: AGPL-3.0-only

package quality

import (
	"context"
	"database/sql"
	"encoding/base64"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

func TestOnlyNewProblemsAreAnnounced(t *testing.T) {
	r := func(id, status string) store.QualityRule {
		return store.QualityRule{ID: id, Name: id, Enabled: true, LastStatus: status, LastCount: 3}
	}
	before := []store.QualityRule{r("still-bad", StatusFail), r("breaks", StatusPass), r("fixed", StatusFail), r("new", ""), r("fine", StatusPass)}
	after := []store.QualityRule{r("still-bad", StatusFail), r("breaks", StatusFail), r("fixed", StatusPass), r("new", StatusError), r("fine", StatusPass)}
	got := strings.Join(newProblems(before, after), "\n")
	for name, want := range map[string]bool{"still-bad": false, "breaks": true, "fixed": false, "new": true, "fine": false} {
		if strings.Contains(got, name) != want {
			t.Errorf("%s: announced=%v, want %v\n%s", name, !want, want, got)
		}
	}
}

func TestRulesAreDueOnceADay(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	for _, c := range []struct {
		rule store.QualityRule
		want bool
	}{
		{store.QualityRule{Enabled: true}, true},
		{store.QualityRule{Enabled: true, LastRunAt: ago(24 * time.Hour)}, true},
		{store.QualityRule{Enabled: true, LastRunAt: ago(2 * time.Hour)}, false},
		{store.QualityRule{Enabled: false}, false},
	} {
		if got := due([]store.QualityRule{c.rule}, now); got != c.want {
			t.Errorf("%+v: due=%v", c.rule, got)
		}
	}
}

func TestDailyRunAlertsOnceForABrokenRule(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	box, err := crypto.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "source.db")
	src, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, err := src.Exec(`CREATE TABLE rates (id INTEGER PRIMARY KEY, v INTEGER); INSERT INTO rates VALUES (1, 5), (2, 500)`); err != nil {
		t.Fatal(err)
	}
	enc, err := box.Encrypt(path)
	if err != nil {
		t.Fatal(err)
	}
	db, err := s.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "prod", EngineType: "sqlite", ConnectionStringEncrypted: enc, SnapshotIntervalSeconds: 900, IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	svc := New(s, box)
	schema := "rates"
	if maps, err := svc.open(ctx, db); err == nil {
		if m, err := maps.GetMetadata(ctx); err == nil && len(m) == 1 {
			schema = m[0].QualifiedName()
		}
		maps.Close()
	}
	limit := 100.0
	if _, err := svc.CreateRule(ctx, store.QualityRule{DatabaseID: db, Name: "rate cap", Table: schema, Kind: KindRange, Columns: []string{"v"}, Max: &limit}); err != nil {
		t.Fatal(err)
	}
	var sent []notify.Notice
	send := func(_ context.Context, n notify.Notice) { sent = append(sent, n) }
	for day := 0; day < 3; day++ {
		svc.RunDue(ctx, time.Now().AddDate(0, 0, day), telemetry.New(s), send)
	}
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "rate cap: 1 problem") {
		t.Fatalf("sent %+v", sent)
	}
}
