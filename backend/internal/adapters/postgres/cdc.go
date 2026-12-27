// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/readonly"
)

// The change feed (opt-in, set up by the database's own DBA; FinDiff issues no DDL):
//
//	-- postgresql.conf:  wal_level = logical
//	SELECT pg_create_logical_replication_slot('findiff_<database>', 'test_decoding');
//
// and a login role with the REPLICATION attribute that can SELECT the monitored tables.
//
// How it is used is deliberately conservative. The feed is only asked WHICH ROWS
// changed (table, operation, primary key); the current content of those rows is then
// read from the table itself. So no value ever travels through the text format of the
// decoder, which means type formatting can never create a false difference. The feed
// is read without consuming it (peek), and confirmed only after the caller has stored
// its results, so a crash replays changes (harmless: applying them twice is a no-op)
// instead of losing them.

const (
	cdcPlugin     = "test_decoding"
	cdcMaxChanges = 200000 // beyond this backlog a full scan is cheaper and safer
	cdcFetchChunk = 300
)

type cdcCache struct {
	slot      string
	startLSN  int64 // the server's position read just before the peek
	confirmed int64 // the slot no longer holds what was committed before this position
	changes   []walChange
	truncated bool
	unusable  error // why this feed cannot be trusted this run; sticky
}

var nonSlotChars = regexp.MustCompile(`[^a-z0-9_]`)

// slotNameFor is the convention a DBA follows: findiff_<database name>.
func slotNameFor(database string) string {
	n := "findiff_" + nonSlotChars.ReplaceAllString(strings.ToLower(database), "_")
	if len(n) > 63 {
		n = n[:63]
	}
	return n
}

func unavailable(format string, a ...any) error {
	return fmt.Errorf("%w: %s", adapters.ErrChangeTrackingVersionExpired, fmt.Sprintf(format, a...))
}

// feedReady checks the server-side prerequisites and returns the slot name.
func (a *Adapter) feedReady(ctx context.Context) (string, error) {
	var db, walLevel string
	var inRecovery bool
	if err := a.db.QueryRowContext(ctx, `SELECT current_database(), current_setting('wal_level'), pg_is_in_recovery()`).Scan(&db, &walLevel, &inRecovery); err != nil {
		return "", unavailable("cannot read server settings: %v", err)
	}
	if walLevel != "logical" {
		return "", unavailable("wal_level is %q, the change feed needs 'logical'", walLevel)
	}
	if inRecovery {
		return "", unavailable("this server is a standby; the change feed needs the primary")
	}
	slot := slotNameFor(db)
	var plugin sql.NullString
	err := a.db.QueryRowContext(ctx, `SELECT plugin FROM pg_replication_slots WHERE slot_name = $1`, slot).Scan(&plugin)
	if err == sql.ErrNoRows {
		return "", unavailable("replication slot %q does not exist (ask your DBA to create it with the %s plugin)", slot, cdcPlugin)
	}
	if err != nil {
		return "", unavailable("cannot read replication slots (does the role have the REPLICATION attribute?): %v", err)
	}
	if plugin.String != cdcPlugin {
		return "", unavailable("slot %q uses plugin %q, expected %s", slot, plugin.String, cdcPlugin)
	}
	return slot, nil
}

// currentLSN is the end of what is safely on disk, which is also how far a slot can be read. The
// written position can be a little ahead of it, and confirming that far would skip changes.
func (a *Adapter) currentLSN(ctx context.Context) (int64, error) {
	var s string
	if err := a.db.QueryRowContext(ctx, `SELECT pg_current_wal_flush_lsn()::text`).Scan(&s); err != nil {
		return 0, err
	}
	return parseLSN(s)
}

// feed loads (once per adapter) everything the slot is holding.
func (a *Adapter) feed(ctx context.Context) (*cdcCache, error) {
	if a.cdc != nil {
		return a.cdc, a.cdc.unusable
	}
	c := &cdcCache{}
	a.cdc = c
	slot, err := a.feedReady(ctx)
	if err != nil {
		c.unusable = err
		return c, err
	}
	c.slot = slot
	if c.startLSN, err = a.currentLSN(ctx); err != nil {
		c.unusable = unavailable("cannot read the current WAL position: %v", err)
		return c, c.unusable
	}

	if c.confirmed, err = a.confirmedLSN(ctx, slot); err != nil {
		c.unusable = unavailable("cannot read the position of the slot: %v", err)
		return c, c.unusable
	}

	const q = `SELECT data FROM pg_logical_slot_peek_changes($1, NULL, $2)`
	if err := readonly.Check(q); err != nil {
		c.unusable = err
		return c, err
	}
	rows, err := a.db.QueryContext(ctx, q, slot, cdcMaxChanges+1)
	if err != nil {
		c.unusable = unavailable("reading the change feed failed: %v", err)
		return c, c.unusable
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			c.unusable = unavailable("reading the change feed failed: %v", err)
			return c, c.unusable
		}
		n++
		if n > cdcMaxChanges {
			c.truncated = true
			break
		}
		ch, perr := parseWalLine(line)
		if perr == errNotAChange {
			continue
		}
		if perr != nil {
			c.unusable = unavailable("could not understand a change record (%v)", perr)
			return c, c.unusable
		}
		c.changes = append(c.changes, *ch)
	}
	if err := rows.Err(); err != nil {
		c.unusable = unavailable("reading the change feed failed: %v", err)
		return c, c.unusable
	}
	if c.truncated {
		c.unusable = unavailable("more than %d changes are waiting; a full scan is cheaper", cdcMaxChanges)
		return c, c.unusable
	}
	return c, nil
}

// SupportsChangeTracking reports whether the feed can serve this table.
func (a *Adapter) SupportsChangeTracking(ctx context.Context, tableName string) (bool, error) {
	if _, err := a.feedReady(ctx); err != nil {
		return false, nil
	}
	var ident string
	if err := a.db.QueryRowContext(ctx, `SELECT relreplident::text FROM pg_class WHERE oid = $1::regclass`, quoteIdent(tableName)).Scan(&ident); err != nil {
		return false, nil
	}
	// 'n' (NOTHING) would make deletes arrive without a key.
	return ident != "n", nil
}

// CurrentChangeVersion is the server's current WAL position.
func (a *Adapter) CurrentChangeVersion(ctx context.Context) (int64, error) {
	return a.currentLSN(ctx)
}

func makeKey(pkColumns []string, tuple map[string]walValue) (common.KeyTuple, error) {
	vals := make([]any, len(pkColumns))
	for i, col := range pkColumns {
		wv, ok := tuple[col]
		if !ok {
			return common.KeyTuple{}, fmt.Errorf("key column %q is missing from a change record", col)
		}
		v, err := keyValue(wv)
		if err != nil {
			return common.KeyTuple{}, err
		}
		vals[i] = v
	}
	return common.NewKeyTuple(vals), nil
}

// FetchRowsChangedSinceVersion returns the rows the feed says changed, resolved against
// the table: present rows with their current content, absent ones as deletes. The version
// argument is not used to filter: a long transaction can commit after later ones began, so
// its changes carry older positions than ones already seen, and filtering by position would
// lose them. The slot itself is the boundary (everything it still holds is unconfirmed), and
// re-seeing a change already applied is harmless. It only tells whether the slot has moved past
// this table, which happens while a table is paused and others are not, or with a new slot.
func (a *Adapter) FetchRowsChangedSinceVersion(ctx context.Context, tableName string, pkColumns []string, sinceVersion int64) ([]adapters.ChangedRow, int64, error) {
	f, err := a.feed(ctx)
	if err != nil {
		return nil, 0, err
	}
	if sinceVersion > 0 && sinceVersion < f.confirmed {
		return nil, 0, unavailable("the server no longer keeps the changes since the last scan of %s", tableName)
	}
	keys := map[string]common.KeyTuple{}
	for _, ch := range f.changes {
		if ch.Table != tableName {
			continue
		}
		var tuples []map[string]walValue
		switch ch.Op {
		case "TRUNCATE":
			return nil, 0, unavailable("table %s was truncated", tableName)
		case "INSERT":
			tuples = append(tuples, ch.NewTuple)
		case "UPDATE":
			tuples = append(tuples, ch.NewTuple)
			if ch.OldKey != nil {
				tuples = append(tuples, ch.OldKey)
			}
		case "DELETE":
			if ch.NoTuple {
				return nil, 0, unavailable("a delete on %s carries no key (REPLICA IDENTITY NOTHING)", tableName)
			}
			tuples = append(tuples, ch.OldKey)
		}
		for _, t := range tuples {
			k, kerr := makeKey(pkColumns, t)
			if kerr != nil {
				return nil, 0, unavailable("%v", kerr)
			}
			keys[k.Canon] = k
		}
	}
	if len(keys) == 0 {
		return nil, f.startLSN, nil
	}
	rows, err := common.ResolveChangedKeys(ctx, a.db, quoteIdent, placeholder, tableName, pkColumns, keys)
	if err != nil {
		return nil, 0, err
	}
	return rows, f.startLSN, nil
}

func (a *Adapter) confirmedLSN(ctx context.Context, slot string) (int64, error) {
	var s sql.NullString
	if err := a.db.QueryRowContext(ctx, `SELECT confirmed_flush_lsn::text FROM pg_replication_slots WHERE slot_name = $1`, slot).Scan(&s); err != nil || !s.Valid {
		return 0, err
	}
	return parseLSN(s.String)
}

// AdvanceChangeFeed confirms everything up to upto, releasing the write-ahead log behind it.
func (a *Adapter) AdvanceChangeFeed(ctx context.Context, upto int64) error {
	slot, err := a.feedReady(ctx)
	if err != nil {
		return err
	}
	confirmed, err := a.confirmedLSN(ctx, slot)
	if err != nil {
		return err
	}
	if upto <= confirmed {
		return nil
	}
	var name string
	var end sql.NullString
	return a.db.QueryRowContext(ctx, `SELECT slot_name::text, end_lsn::text FROM pg_replication_slot_advance($1, $2::pg_lsn)`, slot, formatLSN(upto)).Scan(&name, &end)
}

// ChangeFeedLagBytes is the write-ahead log the slot is holding back.
func (a *Adapter) ChangeFeedLagBytes(ctx context.Context) (int64, error) {
	var db string
	if err := a.db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&db); err != nil {
		return 0, err
	}
	var lag sql.NullInt64
	err := a.db.QueryRowContext(ctx,
		`SELECT pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)::bigint FROM pg_replication_slots WHERE slot_name = $1`, slotNameFor(db)).Scan(&lag)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return lag.Int64, err
}

var (
	_ adapters.ChangeTrackingSupport = (*Adapter)(nil)
	_ adapters.ChangeFeedSlot        = (*Adapter)(nil)
)
