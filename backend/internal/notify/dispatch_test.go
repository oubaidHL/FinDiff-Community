// SPDX-License-Identifier: AGPL-3.0-only

package notify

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

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// recorder is a fake receiver that remembers every request it gets.
type recorder struct {
	mu     sync.Mutex
	bodies []string
	heads  []http.Header
	status int
	srv    *httptest.Server
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{status: http.StatusOK}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.bodies = append(r.bodies, string(b))
		r.heads = append(r.heads, req.Header.Clone())
		st := r.status
		r.mu.Unlock()
		w.WriteHeader(st)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *recorder) count() int      { r.mu.Lock(); defer r.mu.Unlock(); return len(r.bodies) }
func (r *recorder) setStatus(s int) { r.mu.Lock(); r.status = s; r.mu.Unlock() }

func newTestDispatcher(t *testing.T) (*Dispatcher, *store.Store, *crypto.Box) {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	box, err := crypto.New(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	return NewDispatcher(s, box, telemetry.New(s)), s, box
}

func events(table string, n int, changeType string, expected bool) []EventContext {
	out := make([]EventContext, n)
	for i := range out {
		out[i] = EventContext{
			DatabaseID: "db1",
			Expected:   expected,
			Payload: Payload{
				Event: "FINDIFF_CONFIG_CHANGED", Environment: "PROD", TableLabel: table + " label", TableRaw: table,
				ChangeType: changeType, Timestamp: time.Date(2026, 10, 17, 10, 0, 0, 0, time.UTC),
				Changes: []ChangeField{{ColumnLabel: "Rate", OldValue: "1", NewValue: fmt.Sprint(i)}},
			},
		}
	}
	return out
}

func saveChannels(t *testing.T, d *Dispatcher, chs ...ChannelConfig) {
	t.Helper()
	if err := d.SaveChannels(context.Background(), chs); err != nil {
		t.Fatal(err)
	}
}

func TestSlackGetsOneBatchedMessageNotThirty(t *testing.T) {
	d, _, _ := newTestDispatcher(t)
	rec := newRecorder(t)
	saveChannels(t, d, ChannelConfig{ID: "s", Type: "slack", Enabled: true, Name: "ops", WebhookURL: rec.srv.URL})

	d.DispatchBatch(context.Background(), events("TBL_RATES", 30, "UPDATE", false), nil)

	if rec.count() != 1 {
		t.Fatalf("slack received %d requests for 30 events, want 1", rec.count())
	}
	body := rec.bodies[0]
	// compact examples: the table header must not be repeated per event
	if n := strings.Count(body, "Table:"); n != 0 {
		t.Errorf("batched message repeats the verbose per-event block %d times:\n%s", n, body)
	}
	for _, want := range []string{"30 changes", "TBL_RATES", "30 UPDATE", "Examples:", "TBL_RATES label UPDATE: Rate `1` → `0`", "…and 20 more"} {
		if !strings.Contains(body, want) {
			t.Errorf("batched message missing %q:\n%s", want, body)
		}
	}
}

func TestSingleEventKeepsOriginalFormat(t *testing.T) {
	p := events("T", 1, "INSERT", false)[0].Payload
	if got, want := formatBatch([]Payload{p}), formatSummary(p); got != want {
		t.Fatalf("single-event format changed:\n got: %q\nwant: %q", got, want)
	}
}

func TestGenericHTTPKeepsPerEventContractUnlessBatchEnabled(t *testing.T) {
	d, _, _ := newTestDispatcher(t)
	perEvent, batched := newRecorder(t), newRecorder(t)
	saveChannels(t, d,
		ChannelConfig{ID: "a", Type: "generic_http", Enabled: true, Name: "legacy", WebhookURL: perEvent.srv.URL},
		ChannelConfig{ID: "b", Type: "generic_http", Enabled: true, Name: "new", WebhookURL: batched.srv.URL, Batch: true},
	)
	d.DispatchBatch(context.Background(), events("T", 3, "UPDATE", false), nil)

	if perEvent.count() != 3 {
		t.Fatalf("legacy generic_http got %d POSTs, want 3 (one per event)", perEvent.count())
	}
	var single Payload
	if err := json.Unmarshal([]byte(perEvent.bodies[0]), &single); err != nil || single.Event != "FINDIFF_CONFIG_CHANGED" {
		t.Fatalf("per-event body is not the documented payload: %v %s", err, perEvent.bodies[0])
	}
	if batched.count() != 1 {
		t.Fatalf("batch generic_http got %d POSTs, want 1", batched.count())
	}
	var env batchEnvelope
	if err := json.Unmarshal([]byte(batched.bodies[0]), &env); err != nil || env.Event != "FINDIFF_CONFIG_CHANGED_BATCH" || env.Count != 3 || len(env.Events) != 3 {
		t.Fatalf("bad batch envelope: %v %+v", err, env)
	}
}

func TestExpectedChangesSuppressedUnlessRuleOptsIn(t *testing.T) {
	d, _, _ := newTestDispatcher(t)
	rec := newRecorder(t)
	saveChannels(t, d, ChannelConfig{ID: "s", Type: "slack", Enabled: true, Name: "ops", WebhookURL: rec.srv.URL})

	// no rules: expected-only batch sends nothing
	d.DispatchBatch(context.Background(), events("T", 5, "UPDATE", true), nil)
	if rec.count() != 0 {
		t.Fatalf("expected changes were alerted (%d requests)", rec.count())
	}
	// mixed batch: only the unexpected ones go out
	mixed := append(events("T", 2, "UPDATE", true), events("T", 1, "DELETE", false)...)
	d.DispatchBatch(context.Background(), mixed, nil)
	if rec.count() != 1 || !strings.Contains(rec.bodies[0], "DELETE") || strings.Contains(rec.bodies[0], "UPDATE") {
		t.Fatalf("mixed batch should carry only the unexpected DELETE: %v", rec.bodies)
	}

	// a matching rule with include_expected opts back in
	if err := d.SaveRules(context.Background(), []AlertRule{{ID: "r", Name: "all", Enabled: true, IncludeExpected: true}}); err != nil {
		t.Fatal(err)
	}
	d.DispatchBatch(context.Background(), events("T", 2, "UPDATE", true), nil)
	if rec.count() != 2 {
		t.Fatalf("include_expected rule should deliver expected changes, requests=%d", rec.count())
	}
}

func TestRulesRouteToSpecificChannels(t *testing.T) {
	d, _, _ := newTestDispatcher(t)
	risk, general := newRecorder(t), newRecorder(t)
	saveChannels(t, d,
		ChannelConfig{ID: "risk", Type: "slack", Enabled: true, Name: "risk", WebhookURL: risk.srv.URL},
		ChannelConfig{ID: "gen", Type: "slack", Enabled: true, Name: "general", WebhookURL: general.srv.URL},
	)
	if err := d.SaveRules(context.Background(), []AlertRule{
		{ID: "1", Name: "deletes to risk", Enabled: true, ChangeTypes: []string{"DELETE"}, ChannelIDs: []string{"risk"}},
		{ID: "2", Name: "loans to general", Enabled: true, TableNames: []string{"tbl_loans"}, ChannelIDs: []string{"gen"}},
	}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	d.DispatchBatch(ctx, events("TBL_LOANS", 1, "DELETE", false), nil) // matches both rules
	d.DispatchBatch(ctx, events("TBL_LOANS", 1, "UPDATE", false), nil) // rule 2 only (case-insensitive table)
	d.DispatchBatch(ctx, events("TBL_OTHER", 1, "UPDATE", false), nil) // matches nothing

	if risk.count() != 1 {
		t.Errorf("risk channel got %d, want 1 (only the DELETE)", risk.count())
	}
	if general.count() != 2 {
		t.Errorf("general channel got %d, want 2 (both TBL_LOANS events)", general.count())
	}
}

func TestRuleCriteriaAreANDedAndDisabledRulesIgnored(t *testing.T) {
	ev := events("TBL_LOANS", 1, "DELETE", false)[0]
	ev.GroupID = "g1"
	cases := []struct {
		name string
		rule AlertRule
		want bool
	}{
		{"empty rule matches all", AlertRule{Enabled: true}, true},
		{"disabled never matches", AlertRule{Enabled: false}, false},
		{"database mismatch", AlertRule{Enabled: true, DatabaseIDs: []string{"other"}}, false},
		{"database match", AlertRule{Enabled: true, DatabaseIDs: []string{"db1"}}, true},
		{"type OR within field", AlertRule{Enabled: true, ChangeTypes: []string{"INSERT", "delete"}}, true},
		{"AND across fields: table ok, type wrong", AlertRule{Enabled: true, TableNames: []string{"TBL_LOANS"}, ChangeTypes: []string{"INSERT"}}, false},
		{"group match", AlertRule{Enabled: true, GroupIDs: []string{"g1"}}, true},
		{"group rule never matches ungrouped table", AlertRule{Enabled: true, GroupIDs: []string{"g1"}}, true},
	}
	for _, c := range cases {
		if got := c.rule.matches(ev); got != c.want {
			t.Errorf("%s: matches = %v, want %v", c.name, got, c.want)
		}
	}
	ungrouped := ev
	ungrouped.GroupID = ""
	if (AlertRule{Enabled: true, GroupIDs: []string{"g1"}}).matches(ungrouped) {
		t.Error("a group-scoped rule must not match a table that has no group")
	}
}

func TestRulesExistButNoneMatchSendsNothing(t *testing.T) {
	d, _, _ := newTestDispatcher(t)
	rec := newRecorder(t)
	saveChannels(t, d, ChannelConfig{ID: "s", Type: "slack", Enabled: true, Name: "ops", WebhookURL: rec.srv.URL})
	_ = d.SaveRules(context.Background(), []AlertRule{{ID: "1", Enabled: false, Name: "off"}})
	d.DispatchBatch(context.Background(), events("T", 1, "UPDATE", false), nil)
	if rec.count() != 0 {
		t.Fatal("with rules configured, an event matching no enabled rule must not be sent")
	}
}

func TestPagerDutyRequestShape(t *testing.T) {
	d, _, box := newTestDispatcher(t)
	rec := newRecorder(t)
	enc, _ := box.Encrypt("pd-routing-key-123")
	saveChannels(t, d, ChannelConfig{ID: "pd", Type: "pagerduty", Enabled: true, Name: "oncall", APIKeyEncrypted: enc, EndpointURL: rec.srv.URL})

	d.DispatchBatch(context.Background(), events("TBL_RATES", 4, "UPDATE", false), nil)
	if rec.count() != 1 {
		t.Fatalf("pagerduty requests = %d, want 1 per batch", rec.count())
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(rec.bodies[0]), &got); err != nil {
		t.Fatal(err)
	}
	if got["routing_key"] != "pd-routing-key-123" || got["event_action"] != "trigger" {
		t.Errorf("bad routing/action: %v", got)
	}
	if got["dedup_key"] != "findiff:PROD:TBL_RATES" {
		t.Errorf("dedup_key = %v, want a stable per-table key so repeats fold into one incident", got["dedup_key"])
	}
	pl := got["payload"].(map[string]interface{})
	if pl["severity"] != "warning" || !strings.Contains(pl["summary"].(string), "4 changes") {
		t.Errorf("bad payload: %v", pl)
	}
	// the key must be sent in the body, never stored in plaintext in settings
	raw, _, _ := d.store.GetSetting(context.Background(), SettingsKeyChannels)
	if strings.Contains(raw, "pd-routing-key-123") {
		t.Error("API key stored unencrypted in settings")
	}
}

func TestOpsgenieRequestShape(t *testing.T) {
	d, _, box := newTestDispatcher(t)
	rec := newRecorder(t)
	enc, _ := box.Encrypt("og-key-xyz")
	saveChannels(t, d, ChannelConfig{ID: "og", Type: "opsgenie", Enabled: true, Name: "genie", APIKeyEncrypted: enc, EndpointURL: rec.srv.URL})

	d.DispatchBatch(context.Background(), events("TBL_RATES", 2, "DELETE", false), nil)
	if rec.count() != 1 {
		t.Fatalf("opsgenie requests = %d, want 1", rec.count())
	}
	if h := rec.heads[0].Get("Authorization"); h != "GenieKey og-key-xyz" {
		t.Errorf("Authorization = %q", h)
	}
	var got map[string]interface{}
	_ = json.Unmarshal([]byte(rec.bodies[0]), &got)
	if got["alias"] != "findiff:PROD:TBL_RATES" || got["priority"] != "P3" {
		t.Errorf("bad opsgenie body: %v", got)
	}
	if len(got["message"].(string)) > 130 {
		t.Error("opsgenie message exceeds the 130 char API limit")
	}
}

func TestIncidentChannelWithoutKeyFailsClearly(t *testing.T) {
	d, _, _ := newTestDispatcher(t)
	err := d.SendTest(context.Background(), ChannelConfig{Type: "pagerduty", Name: "x"}, events("T", 1, "UPDATE", false)[0].Payload)
	if err == nil || !strings.Contains(err.Error(), "no API key") {
		t.Fatalf("want a clear missing-key error, got %v", err)
	}
}

func TestDigestQueuesThenFlushesOneMessage(t *testing.T) {
	d, s, _ := newTestDispatcher(t)
	rec := newRecorder(t)
	saveChannels(t, d, ChannelConfig{ID: "dg", Type: "slack", Enabled: true, Name: "daily", WebhookURL: rec.srv.URL, Delivery: DeliveryDigest})
	ctx := context.Background()

	d.DispatchBatch(ctx, events("TBL_A", 3, "UPDATE", false), nil)
	d.DispatchBatch(ctx, events("TBL_B", 2, "INSERT", false), nil)
	if rec.count() != 0 {
		t.Fatal("digest channel must not send immediately")
	}
	if n, _ := s.CountDigestItems(ctx); n != 5 {
		t.Fatalf("queued = %d, want 5", n)
	}

	n, err := d.FlushDigests(ctx)
	if err != nil || n != 5 {
		t.Fatalf("flush = %d, %v; want 5 delivered", n, err)
	}
	if rec.count() != 1 {
		t.Fatalf("digest sent %d messages, want exactly 1", rec.count())
	}
	for _, want := range []string{"5 changes", "TBL_A", "3 UPDATE", "TBL_B", "2 INSERT"} {
		if !strings.Contains(rec.bodies[0], want) {
			t.Errorf("digest missing %q:\n%s", want, rec.bodies[0])
		}
	}
	if left, _ := s.CountDigestItems(ctx); left != 0 {
		t.Fatalf("queue not cleared after successful send: %d left", left)
	}
	if n, _ := d.FlushDigests(ctx); n != 0 || rec.count() != 1 {
		t.Fatal("flushing an empty queue must send nothing")
	}
}

func TestFailedDigestKeepsQueueForRetry(t *testing.T) {
	d, s, _ := newTestDispatcher(t)
	rec := newRecorder(t)
	saveChannels(t, d, ChannelConfig{ID: "dg", Type: "slack", Enabled: true, Name: "daily", WebhookURL: rec.srv.URL, Delivery: DeliveryDigest})
	ctx := context.Background()
	d.DispatchBatch(ctx, events("TBL_A", 2, "UPDATE", false), nil)

	rec.setStatus(http.StatusInternalServerError)
	if n, _ := d.FlushDigests(ctx); n != 0 {
		t.Fatalf("delivered = %d on a failing endpoint", n)
	}
	if left, _ := s.CountDigestItems(ctx); left != 2 {
		t.Fatalf("failed send must keep the queue, %d left", left)
	}

	rec.setStatus(http.StatusOK)
	if n, _ := d.FlushDigests(ctx); n != 2 {
		t.Fatalf("retry delivered = %d, want 2", n)
	}
	if left, _ := s.CountDigestItems(ctx); left != 0 {
		t.Fatalf("queue should be empty after retry, %d left", left)
	}
}

func TestDisabledDigestChannelKeepsItsQueue(t *testing.T) {
	d, s, _ := newTestDispatcher(t)
	rec := newRecorder(t)
	ctx := context.Background()
	saveChannels(t, d, ChannelConfig{ID: "dg", Type: "slack", Enabled: true, Name: "daily", WebhookURL: rec.srv.URL, Delivery: DeliveryDigest})
	d.DispatchBatch(ctx, events("T", 1, "UPDATE", false), nil)
	saveChannels(t, d, ChannelConfig{ID: "dg", Type: "slack", Enabled: false, Name: "daily", WebhookURL: rec.srv.URL, Delivery: DeliveryDigest})

	if n, _ := d.FlushDigests(ctx); n != 0 || rec.count() != 0 {
		t.Fatal("disabled channel must not be flushed")
	}
	if left, _ := s.CountDigestItems(ctx); left != 1 {
		t.Fatalf("queue lost for a disabled channel: %d", left)
	}
}

func TestOneFailingChannelDoesNotBlockOthers(t *testing.T) {
	d, _, _ := newTestDispatcher(t)
	bad, good := newRecorder(t), newRecorder(t)
	bad.setStatus(http.StatusBadGateway)
	saveChannels(t, d,
		ChannelConfig{ID: "bad", Type: "slack", Enabled: true, Name: "bad", WebhookURL: bad.srv.URL},
		ChannelConfig{ID: "good", Type: "slack", Enabled: true, Name: "good", WebhookURL: good.srv.URL},
	)
	d.DispatchBatch(context.Background(), events("T", 2, "UPDATE", false), nil)
	if good.count() != 1 {
		t.Fatalf("healthy channel got %d messages, want 1", good.count())
	}
}

func TestDailySummaryNeverPagesIncidentToolsButReachesChatChannels(t *testing.T) {
	d, _, box := newTestDispatcher(t)
	slack, pd, og := newRecorder(t), newRecorder(t), newRecorder(t)
	enc, _ := box.Encrypt("key")
	saveChannels(t, d,
		ChannelConfig{ID: "s", Type: "slack", Enabled: true, Name: "chat", WebhookURL: slack.srv.URL},
		ChannelConfig{ID: "p", Type: "pagerduty", Enabled: true, Name: "pd", APIKeyEncrypted: enc, EndpointURL: pd.srv.URL},
		ChannelConfig{ID: "o", Type: "opsgenie", Enabled: true, Name: "og", APIKeyEncrypted: enc, EndpointURL: og.srv.URL},
	)
	summary := EventContext{DatabaseID: "db1", Payload: Payload{Event: EventDailySummary, Environment: "PROD", TableLabel: "PROD", TableRaw: "PROD", ChangeType: "AI_DAILY_SUMMARY",
		Changes: []ChangeField{{ColumnLabel: "Summary", NewValue: "Quiet day."}}}}
	d.DispatchBatch(context.Background(), []EventContext{summary}, nil)
	if slack.count() != 1 {
		t.Fatalf("chat channel should get the summary, got %d", slack.count())
	}
	if pd.count() != 0 || og.count() != 0 {
		t.Fatalf("an informational summary opened an incident: pagerduty=%d opsgenie=%d", pd.count(), og.count())
	}
	// real alerts still reach the incident tools in the same configuration
	d.DispatchBatch(context.Background(), events("T", 2, "DELETE", false), nil)
	if pd.count() != 1 || og.count() != 1 {
		t.Fatalf("real alerts must still reach incident tools: pagerduty=%d opsgenie=%d", pd.count(), og.count())
	}
}

func TestSummariesFromSeveralDatabasesFormatAsProse(t *testing.T) {
	mk := func(db, text string) Payload {
		return Payload{Event: EventDailySummary, TableLabel: db, TableRaw: db, Changes: []ChangeField{{ColumnLabel: "Summary", NewValue: text}}}
	}
	got := formatBatch([]Payload{mk("PROD", "Two rates changed."), mk("UAT", "Nothing notable.")})
	for _, want := range []string{"Daily summary — PROD", "Two rates changed.", "Daily summary — UAT", "Nothing notable."} {
		if !strings.Contains(got, want) {
			t.Errorf("combined digest missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "changes* detected") {
		t.Errorf("summaries were rendered like a change batch:\n%s", got)
	}
}
