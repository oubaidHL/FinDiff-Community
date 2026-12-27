// SPDX-License-Identifier: AGPL-3.0-only

package dailysummary

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

func at(h, m int) time.Time { return time.Date(2026, 10, 17, h, m, 0, 0, time.Local) }

func TestDueDecisions(t *testing.T) {
	cfg := Config{Enabled: true, Hour: 8}
	empty := State{LastSentDate: map[string]string{}, LastFailure: map[string]string{}}
	sent := State{LastSentDate: map[string]string{"db": "2026-10-17"}, LastFailure: map[string]string{}}
	failed30 := State{LastSentDate: map[string]string{}, LastFailure: map[string]string{"db": at(8, 30).Format(time.RFC3339)}}

	cases := []struct {
		name string
		cfg  Config
		st   State
		now  time.Time
		want bool
	}{
		{"disabled", Config{Enabled: false, Hour: 8}, empty, at(9, 0), false},
		{"before the hour", cfg, empty, at(7, 59), false},
		{"at the hour", cfg, empty, at(8, 0), true},
		{"catch-up after a restart later that day", cfg, empty, at(15, 30), true},
		{"already sent today", cfg, sent, at(9, 0), false},
		{"next day sends again", cfg, sent, at(8, 0).AddDate(0, 0, 1), true},
		{"within an hour of a failure: wait", cfg, failed30, at(9, 0), false},
		{"an hour after a failure: retry", cfg, failed30, at(9, 31), true},
	}
	for _, c := range cases {
		if got := Due(c.cfg, c.st, "db", c.now); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestNormalizeConfig(t *testing.T) {
	if c := normalize(Config{Language: "de", Hour: 99}); c.Language != "en" || c.Hour != 8 {
		t.Fatalf("bad values must fall back to safe defaults: %+v", c)
	}
	if c := normalize(Config{Language: "fr", Hour: 0}); c.Language != "fr" || c.Hour != 0 {
		t.Fatalf("valid values must be kept (hour 0 is midnight, not 'unset'): %+v", c)
	}
	if DefaultConfig().Enabled || DefaultConfig().IncludeValues {
		t.Fatal("the summary and sending cell values must both be OFF by default")
	}
}

// ---- end-to-end with a fake LLM and a fake webhook ----

type harness struct {
	svc      *Service
	st       *store.Store
	clock    time.Time
	llmCalls int
	prompts  []string
	llmFail  bool
	mu       sync.Mutex
	hooks    []string
	dbID     string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{clock: at(9, 0)}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h.st = st
	box, _ := crypto.New(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	rec := telemetry.New(st)

	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.llmCalls++
		var req struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		if n := len(req.Messages); n > 0 {
			h.prompts = append(h.prompts, req.Messages[n-1].Content)
		}
		fail := h.llmFail
		h.mu.Unlock()
		if fail {
			http.Error(w, `{"error":{"message":"overloaded"}}`, http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Two rate rows changed in Pricing."}}]}`)
	}))
	t.Cleanup(llm.Close)

	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.hooks = append(h.hooks, string(b))
		h.mu.Unlock()
	}))
	t.Cleanup(hook.Close)

	aiSvc := ai.NewService(st, box, t.TempDir())
	ctx := context.Background()
	if err := aiSvc.SaveProviderConfig(ctx, ai.ProviderConfig{Provider: "custom", BaseURL: llm.URL, Model: "m", Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	disp := notify.NewDispatcher(st, box, rec)
	if err := disp.SaveChannels(ctx, []notify.ChannelConfig{{ID: "s", Type: "slack", Enabled: true, Name: "ops", WebhookURL: hook.URL}}); err != nil {
		t.Fatal(err)
	}
	h.svc = New(st, aiSvc, disp, rec)
	h.svc.now = func() time.Time { return h.clock }

	id, err := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "PROD", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 900, IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	h.dbID = id
	if err := h.svc.SaveConfig(ctx, Config{Enabled: true, Hour: 8, Language: "en"}); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) addEvents(t *testing.T, n int, when time.Time) {
	t.Helper()
	for i := 0; i < n; i++ {
		e := store.DiffEvent{DatabaseID: h.dbID, TableName: "TBL_RATES", ChangeType: "UPDATE", RowPrimaryKey: fmt.Sprint(i),
			OldValuesJSON: `{"rate":"4.50-SECRET"}`, NewValuesJSON: `{"rate":"5.20-SECRET"}`, DetectedAt: when.UTC()}
		if err := h.st.InsertDiffEvent(context.Background(), &e); err != nil {
			t.Fatal(err)
		}
	}
}

func (h *harness) counts() (llm, hooks int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.llmCalls, len(h.hooks)
}

func TestDailyFlow(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.addEvents(t, 3, h.clock.Add(-3*time.Hour))

	// before the configured hour: nothing happens
	h.clock = at(7, 0)
	h.svc.RunDue(ctx)
	if l, w := h.counts(); l != 0 || w != 0 {
		t.Fatalf("ran before its hour: llm=%d hooks=%d", l, w)
	}

	// at the hour: one model call, one delivered message in prose
	h.clock = at(9, 0)
	h.svc.RunDue(ctx)
	l, w := h.counts()
	if l != 1 || w != 1 {
		t.Fatalf("want 1 LLM call and 1 message, got llm=%d hooks=%d", l, w)
	}
	if !strings.Contains(h.hooks[0], "Two rate rows changed in Pricing.") || !strings.Contains(h.hooks[0], "Daily summary") {
		t.Fatalf("message should carry the summary as prose:\n%s", h.hooks[0])
	}
	if strings.Contains(h.hooks[0], "Summary: `") {
		t.Fatalf("summary was rendered as a column-diff bullet instead of prose:\n%s", h.hooks[0])
	}
	// privacy default: row values never reached the model
	if strings.Contains(h.prompts[0], "SECRET") || strings.Contains(h.prompts[0], "4.50") {
		t.Fatalf("cell values were sent although include_values is off:\n%s", h.prompts[0])
	}
	if !strings.Contains(h.prompts[0], "TBL_RATES") || !strings.Contains(h.prompts[0], "3 updated") {
		t.Fatalf("prompt should carry counts per table:\n%s", h.prompts[0])
	}

	// the same day, later ticks: silent
	h.clock = at(9, 10)
	h.svc.RunDue(ctx)
	h.clock = at(17, 0)
	h.svc.RunDue(ctx)
	if l, w := h.counts(); l != 1 || w != 1 {
		t.Fatalf("repeated within the same day: llm=%d hooks=%d", l, w)
	}

	// next day with nothing new in the last 24h: no model call, no message (quiet day)
	h.clock = at(9, 0).AddDate(0, 0, 1).Add(2 * time.Hour)
	h.svc.RunDue(ctx)
	if l, w := h.counts(); l != 1 || w != 1 {
		t.Fatalf("a quiet day must cost nothing and send nothing: llm=%d hooks=%d", l, w)
	}
}

func TestValuesAreSentOnlyWhenOptedIn(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.addEvents(t, 1, h.clock.Add(-time.Hour))
	if err := h.svc.SaveConfig(ctx, Config{Enabled: true, Hour: 8, Language: "en", IncludeValues: true}); err != nil {
		t.Fatal(err)
	}
	h.svc.RunDue(ctx)
	if len(h.prompts) != 1 || !strings.Contains(h.prompts[0], "4.50-SECRET -> 5.20-SECRET") {
		t.Fatalf("opted-in values should be in the prompt: %v", h.prompts)
	}
}

func TestProviderFailureRetriesAfterAnHourNotEveryTick(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.addEvents(t, 2, h.clock.Add(-time.Hour))
	h.llmFail = true

	h.clock = at(9, 0)
	h.svc.RunDue(ctx)
	if l, w := h.counts(); l != 1 || w != 0 {
		t.Fatalf("first attempt: llm=%d hooks=%d (want one failed call, nothing sent)", l, w)
	}
	for _, m := range []int{10, 20, 30, 50} { // ticks inside the hour must not hammer the provider
		h.clock = at(9, m)
		h.svc.RunDue(ctx)
	}
	if l, _ := h.counts(); l != 1 {
		t.Fatalf("retried within the hour: llm=%d", l)
	}

	h.llmFail = false
	h.clock = at(10, 1)
	h.svc.RunDue(ctx)
	if l, w := h.counts(); l != 2 || w != 1 {
		t.Fatalf("retry after an hour should succeed and send once: llm=%d hooks=%d", l, w)
	}
	h.clock = at(11, 0)
	h.svc.RunDue(ctx)
	if _, w := h.counts(); w != 1 {
		t.Fatal("must not send again after the successful retry")
	}
}

func TestOnlyActiveDatabasesAndDisabledConfigAreSkipped(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.addEvents(t, 1, h.clock.Add(-time.Hour))
	_ = h.svc.SaveConfig(ctx, Config{Enabled: false, Hour: 8, Language: "en"})
	h.svc.RunDue(ctx)
	if l, _ := h.counts(); l != 0 {
		t.Fatal("disabled summary must not call the model")
	}
}

func TestBuildCoversGroupsExpectedAndSchemaChanges(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.addEvents(t, 2, h.clock.Add(-time.Hour))
	_ = h.st.InsertSchemaChanges(ctx, []store.SchemaChangeRow{{DatabaseID: h.dbID, TableName: "TBL_RATES", Kind: "COLUMN_DROPPED", ColumnName: "legacy", DetectedAt: h.clock.Add(-30 * time.Minute)}})
	in, err := h.svc.Build(ctx, h.dbID, Config{Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if in.TotalEvents != 2 || len(in.Tables) != 1 || in.Tables[0].Updates != 2 {
		t.Fatalf("counts wrong: %+v", in)
	}
	if len(in.SchemaChanges) != 1 || in.SchemaChanges[0] != "COLUMN_DROPPED TBL_RATES.legacy" {
		t.Fatalf("schema changes: %v", in.SchemaChanges)
	}
	// a database with neither events nor structure changes reports nothing
	id2, _ := h.st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "QUIET", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 900, IsActive: true})
	if _, err := h.svc.Build(ctx, id2, Config{}); err != ErrNothingToReport {
		t.Fatalf("want ErrNothingToReport, got %v", err)
	}
}

func TestCountsPerTableCoverTheWholeDay(t *testing.T) {
	h := newHarness(t)
	h.addEvents(t, maxSampleEvents+50, h.clock.Add(-3*time.Hour)) // more than the sample holds
	e := store.DiffEvent{DatabaseID: h.dbID, TableName: "TBL_OLD", ChangeType: "DELETE", RowPrimaryKey: "1", DetectedAt: h.clock.Add(-10 * time.Hour).UTC()}
	if err := h.st.InsertDiffEvent(context.Background(), &e); err != nil {
		t.Fatal(err)
	}
	in, err := h.svc.Build(context.Background(), h.dbID, Config{})
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Tables) != 2 || in.Tables[0].Updates != maxSampleEvents+50 || in.Tables[1].Table != "TBL_OLD" || in.Tables[1].Deletes != 1 {
		t.Errorf("total %d but per table %+v", in.TotalEvents, in.Tables)
	}
	if len(in.Sample) != maxSampleEvents {
		t.Errorf("sample of %d", len(in.Sample))
	}
}
