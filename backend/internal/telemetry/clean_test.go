// SPDX-License-Identifier: AGPL-3.0-only

package telemetry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

// Messages in the words of 1.1.1, with invented addresses and passwords.
func TestOldMessagesAreCleanedOnce(t *testing.T) {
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
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	database := func(id, conn string) {
		enc, err := box.Encrypt(conn)
		if err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO monitored_databases (id, name, engine_type, connection_string_encrypted) VALUES (?, ?, 'mysql', ?)`, id, id, enc)
	}
	database("shop", "app:Quiet Lamp/77@tcp(db.example:3306)/shop")
	database("same", "orders:orders@tcp(db.example:3306)/orders") // no secret worth hiding, and a common word
	database("words", "app:customers@tcp(db.example:3306)/crm")   // the password is also a table
	if err := s.SetSetting(ctx, "notification_channels", `[{"webhook_url":"hooks.example/noscheme/T0"}]`); err != nil {
		t.Fatal(err)
	}

	secrets := []string{"T1/B1", "Quiet", "Lamp", "Pine", "gone%2Fsecret", "noscheme", "AIzaInvented", "W1/x", "Birch", "Maple", "Cedar", "Willow", "Aspen"}
	rec := New(s)
	for _, m := range []string{
		`Post "https://hooks.example/services/T1/B1/abc": dial tcp: lookup hooks.example: no such host`,
		`Post "hooks.example/noscheme/T0": unsupported protocol scheme ""`,
		`parse "oracle://app:Pine/x@y@db.example:1521/XE": invalid port ":Pine" after host`,
		`cannot parse "postgres://app:gone%2Fsecret@db.example/x"`,
		`invalid DSN: default addr for network 'Quiet Lamp' unknown`,
		`login with Quiet Lamp/77 refused`,
		`Post "https://ai.example/v1/m:generate?key=AIzaInvented&alt=1": EOF`,
		// Passwords that were replaced since, so only the form gives them away.
		`cannot connect: server=db.example;user id=app;password=Birch/1;database=x`,
		`cannot connect: host=db.example password = 'Maple tree' dbname=x`,
		`open failed: app:Cedar#1@tcp(db.example:3306)/x: refused`,
		`invalid DSN "app:Willow tree@tcp(db.example:3306)/x"`,
		`cannot parse "postgres://app:Aspen tree@db.example/x"`,
	} {
		rec.Emit(ctx, "WEBHOOK_FAILED", "notify", Error, nil, m, map[string]any{"error": m, "rows": 12345678901234567, "list": []string{m}})
	}
	kept := `table orders of "shop": 3 rows <b> & 'x' at https://db.example failed`
	rec.Emit(ctx, "SNAPSHOT_FAILED", "diffengine", Error, nil, kept, map[string]any{"table": "orders"})
	word := `table customers: a new version is at https://github.com/NETWORKINI/FinDiff/releases/tag/v1.1.1`
	rec.Emit(ctx, "UPDATE_AVAILABLE", "x", Info, nil, word, nil)
	exec(`INSERT INTO dump_schedules (id, name, kind, database_id, interval_minutes, next_run_at, created_at, last_status)
		VALUES ('s', 's', 'export', 'shop', 60, 'x', 'x', 'failed: Put "https://s3.example/W1/x"')`)
	exec(`INSERT INTO scan_runs (id, database_id, table_name, strategy, error_message, started_at, finished_at)
		VALUES ('r', 'shop', 't', 'full', 'open mysql://app:Pine@h', 'x', 'x'), ('r2', 'shop', 't', 'full', NULL, 'x', 'x')`)
	exec(`INSERT INTO dump_jobs (id, kind, status, error, created_at) VALUES ('j', 'export', 'failed', 'Put "https://s3.example/W1/x"', 'x')`)
	exec(`INSERT INTO dump_job_logs (job_id, seq, ts, level, message) VALUES ('j', 1, 'x', 'error', 'Put "https://s3.example/W1/x"')`)

	everything := func() string {
		var all strings.Builder
		for _, m := range messageColumns {
			rows, err := s.DB().QueryContext(ctx, `SELECT COALESCE(`+m.column+`, '') FROM `+m.table)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var text string
				if err := rows.Scan(&text); err != nil {
					t.Fatal(err)
				}
				if m.json && text != "" && !json.Valid([]byte(text)) {
					t.Errorf("no longer JSON: %s", text)
				}
				all.WriteString(text + "\n")
			}
			rows.Close()
		}
		return all.String()
	}
	if before := everything(); !strings.Contains(before, "T1/B1") {
		t.Fatal("the test stored nothing to clean")
	}
	if err := CleanOldMessages(ctx, s, box); err != nil {
		t.Fatal(err)
	}
	after := everything()
	for _, secret := range secrets {
		if strings.Contains(after, secret) {
			t.Errorf("%q is still there:\n%s", secret, after)
		}
	}
	for _, want := range []string{kept, word, `open failed: ***@tcp(db.example:3306)/x: refused`, `user id=app;password=***;database=x`, `{"table":"orders"}`, "12345678901234567", `Post "https://hooks.example/***": dial tcp: lookup hooks.example: no such host`} {
		if !strings.Contains(after, want) {
			t.Errorf("%q is missing:\n%s", want, after)
		}
	}

	// Only once: later messages are written clean, and going through them at every start costs time.
	rec.Emit(ctx, "X", "x", Info, nil, "https://hooks.example/later", nil)
	if err := CleanOldMessages(ctx, s, box); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(everything(), "/later") {
		t.Error("the messages were gone through a second time")
	}
}

func TestALongHistoryIsCleanedCompletely(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	box, _ := crypto.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if _, err := s.DB().ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 4500)
		INSERT INTO app_events (id, event_type, source_module, severity, message) SELECT 'e'||i, 'X', 'x', 'INFO', 'Post "https://h.example/secret"' FROM n`); err != nil {
		t.Fatal(err)
	}
	if err := CleanOldMessages(ctx, s, box); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM app_events WHERE message LIKE '%secret%'`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d left, %v", left, err)
	}
}
