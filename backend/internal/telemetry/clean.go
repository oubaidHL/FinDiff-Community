// SPDX-License-Identifier: AGPL-3.0-only

package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/store"
)

// settingCleaned says that the messages of versions up to 1.1.1 were gone through.
const settingCleaned = "old_messages_cleaned"

const hidden = "***"

// releaseLinks are the one kind of web address in a message that is a link for the reader.
const releaseLinks = "https://github.com/"

// messageColumns are the places where error texts of drivers and web requests are kept.
var messageColumns = []struct {
	table, column string
	json          bool
}{
	{"app_events", "message", false},
	{"app_events", "metadata_json", true},
	{"scan_runs", "error_message", false},
	{"dump_jobs", "error", false},
	{"dump_job_logs", "message", false},
	{"dump_schedules", "last_status", false},
	{"dump_destinations", "last_error", false},
	{"drift_watches", "last_error", false},
	{"report_schedules", "last_error", false},
	{"quality_rules", "last_error", false},
}

// CleanOldMessages takes passwords and webhook addresses out of the messages that versions up to
// 1.1.1 stored. It runs once, at the start after the upgrade; an interrupted run starts over.
func CleanOldMessages(ctx context.Context, s *store.Store, box *crypto.Box) error {
	if _, done, err := s.GetSetting(ctx, settingCleaned); err != nil || done {
		return err
	}
	c, err := newCleaner(ctx, s, box)
	if err != nil {
		return err
	}
	for _, m := range messageColumns {
		clean := c.text
		if m.json {
			clean = c.json
		}
		if err := cleanColumn(ctx, s, m.table, m.column, clean); err != nil {
			return fmt.Errorf("cleaning %s.%s: %w", m.table, m.column, err)
		}
	}
	return s.SetSetting(ctx, settingCleaned, "true")
}

// cleanColumn goes through one column in portions, because the store has one connection and the
// table may be long. Only messages that hold something to hide are written.
func cleanColumn(ctx context.Context, s *store.Store, table, column string, clean func(string) string) error {
	type message struct {
		id   int64
		text string
	}
	last := int64(-1 << 63)
	for {
		rows, err := s.DB().QueryContext(ctx, `SELECT rowid, `+column+` FROM `+table+`
			WHERE rowid > ? AND `+column+` <> '' ORDER BY rowid LIMIT 2000`, last)
		if err != nil {
			return err
		}
		n := 0
		var changed []message
		for rows.Next() {
			var m message
			if err := rows.Scan(&m.id, &m.text); err != nil {
				rows.Close()
				return err
			}
			n, last = n+1, m.id
			if after := clean(m.text); after != m.text {
				changed = append(changed, message{m.id, after})
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(changed) > 0 {
			tx, err := s.DB().BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			for _, m := range changed {
				if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET `+column+` = ? WHERE rowid = ?`, m.text, m.id); err != nil {
					_ = tx.Rollback()
					return err
				}
			}
			if err := tx.Commit(); err != nil {
				return err
			}
		}
		if n == 0 {
			return nil
		}
	}
}

type cleaner struct{ known []string }

var (
	// user:password@ in any address; up to the last @, since a password may hold one.
	addressLogin = regexp.MustCompile(`://[^\s"']*@`)
	// The same for the address of a database, where the password may also hold a space.
	databaseLogin = regexp.MustCompile(`(?i)\b((?:postgres|postgresql|mysql|mariadb|oracle|sqlserver|mssql)://)[^"'\n]*@`)
	// user:password@tcp(host), with a space only inside quotes.
	mysqlLogin = regexp.MustCompile(`(["'])[^"':]*:[^"']*@(tcp|unix)\(|()[^\s"':]*:[^\s"']*@(tcp|unix)\(`)
	loginPair  = regexp.MustCompile(`(?i)\b(password|pwd)(\s*=\s*)('[^']*'|[^\s;&"']+)`)
	// Everything after the host: for Slack, Teams and the like that part is the secret.
	webAddress = regexp.MustCompile(`(https?://[^\s"'/?#\\]+)[/?#][^\s"']*`)
	// Pieces of an address that the drivers quote when they cannot read it.
	brokenPiece = regexp.MustCompile(`(invalid port |invalid URL escape |default addr for network )("[^"]*"|'[^']*')`)
	brokenHost  = regexp.MustCompile(`(lookup )[^\s"']*@`)

	plainWord      = regexp.MustCompile(`^[a-z]+$`)
	passwordInURL  = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.-]*://)?[^:/@]*:(.*)@`)
	passwordInPair = regexp.MustCompile(`(?i)(?:^|[\s;?&])(?:password|pwd)\s*=\s*('[^']*'|[^\s;&]+)`)
)

// newCleaner collects the webhook addresses and passwords that are stored now; the patterns above
// find the ones that were replaced since.
func newCleaner(ctx context.Context, s *store.Store, box *crypto.Box) (*cleaner, error) {
	c := &cleaner{}
	raw, _, err := s.GetSetting(ctx, "notification_channels")
	if err != nil {
		return nil, err
	}
	var channels []struct {
		WebhookURL string `json:"webhook_url"`
	}
	_ = json.Unmarshal([]byte(raw), &channels) // unreadable channels cannot have sent anything
	for _, ch := range channels {
		if len(ch.WebhookURL) >= 6 {
			c.known = append(c.known, ch.WebhookURL)
		}
	}

	rows, err := s.DB().QueryContext(ctx, `SELECT connection_string_encrypted, import_connection_string_encrypted FROM monitored_databases`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var read, write string
		if err := rows.Scan(&read, &write); err != nil {
			return nil, err
		}
		for _, encrypted := range []string{read, write} {
			if encrypted == "" {
				continue
			}
			if conn, err := box.DecryptConnection(encrypted); err == nil {
				c.known = append(c.known, passwords(conn)...)
			}
		}
	}
	return c, rows.Err()
}

// passwords lists the password of a connection string in the forms a message can hold it. A short
// one, one that is also the name of the user or the database, or one that is a plain word (it may
// be the name of a table) is left alone: hiding it everywhere would spoil other messages and give
// it away. Where it stands as a password, the patterns above find it.
func passwords(conn string) []string {
	var found []string
	if m := passwordInURL.FindStringSubmatch(conn); m != nil {
		found = append(found, m[1])
	}
	for _, m := range passwordInPair.FindAllStringSubmatch(conn, -1) {
		found = append(found, strings.Trim(m[1], "'"))
	}
	var out []string
	for _, p := range found {
		if len(p) < 6 || strings.Count(conn, p) > 1 || plainWord.MatchString(p) {
			continue
		}
		out = append(out, p)
		if plain, err := url.PathUnescape(p); err == nil && plain != p && len(plain) >= 6 {
			out = append(out, plain)
		}
		for _, form := range []string{url.PathEscape(p), url.QueryEscape(p)} {
			if form != p {
				out = append(out, form)
			}
		}
	}
	return out
}

func (c *cleaner) text(s string) string {
	for _, k := range c.known {
		s = strings.ReplaceAll(s, k, hidden)
	}
	s = addressLogin.ReplaceAllString(s, "://"+hidden+"@")
	s = databaseLogin.ReplaceAllString(s, "$1"+hidden+"@")
	s = mysqlLogin.ReplaceAllString(s, "$1"+hidden+"@$2$4(")
	s = loginPair.ReplaceAllString(s, "$1$2"+hidden)
	s = webAddress.ReplaceAllStringFunc(s, func(address string) string {
		if strings.HasPrefix(address, releaseLinks) {
			return address
		}
		return webAddress.ReplaceAllString(address, "$1/"+hidden)
	})
	s = brokenPiece.ReplaceAllString(s, `$1"`+hidden+`"`)
	return brokenHost.ReplaceAllString(s, "$1"+hidden+"@")
}

// json cleans the texts inside the details of a message, so that they stay readable JSON.
func (c *cleaner) json(s string) string {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return c.text(s)
	}
	changed := false
	v = c.walk(v, &changed)
	if !changed {
		return s
	}
	var b bytes.Buffer
	if err := json.NewEncoder(&b).Encode(v); err != nil {
		return c.text(s)
	}
	return strings.TrimSpace(b.String())
}

func (c *cleaner) walk(v any, changed *bool) any {
	switch x := v.(type) {
	case string:
		after := c.text(x)
		*changed = *changed || after != x
		return after
	case []any:
		for i := range x {
			x[i] = c.walk(x[i], changed)
		}
	case map[string]any:
		for k := range x {
			x[k] = c.walk(x[k], changed)
		}
	}
	return v
}
