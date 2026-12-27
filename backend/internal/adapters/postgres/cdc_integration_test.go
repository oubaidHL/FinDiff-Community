// SPDX-License-Identifier: AGPL-3.0-only

package postgres

// Needs a server started with wal_level=logical. Skipped unless set:
//
//	FINDIFF_TEST_PG_LOGICAL     e.g. postgres://postgres:pgpass@localhost:55434/app?sslmode=disable
//	FINDIFF_TEST_PG_NOLOGICAL   a server whose wal_level is NOT logical (to test refusal)

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

type feedEnv struct {
	t   *testing.T
	dsn string
	db  *sql.DB
	ctx context.Context
}

func newFeedEnv(t *testing.T) *feedEnv {
	t.Helper()
	dsn := os.Getenv("FINDIFF_TEST_PG_LOGICAL")
	if dsn == "" {
		t.Skip("FINDIFF_TEST_PG_LOGICAL not set")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &feedEnv{t: t, dsn: dsn, db: db, ctx: context.Background()}
	e.exec(`select pg_drop_replication_slot(slot_name) from pg_replication_slots where slot_name = 'findiff_app'`)
	for _, tbl := range []string{"loans", "docs", "pairs", "noident", "bad_pk"} {
		e.exec(`drop table if exists ` + tbl + ` cascade`)
	}
	e.exec(`create table loans(id integer primary key, client text, amount numeric(12,2))`)
	e.exec(`create table docs(id uuid primary key, title text)`)
	e.exec(`create table pairs(a integer, b text, v text, primary key (a, b))`)
	e.exec(`create table noident(id integer primary key, v text)`)
	e.exec(`alter table noident replica identity nothing`)
	e.exec(`create table bad_pk(ts timestamp primary key, v text)`)
	e.exec(`select pg_create_logical_replication_slot('findiff_app', 'test_decoding')`) // what the DBA does
	return e
}

func (e *feedEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Exec(q, args...); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
}

// adapter returns a fresh Adapter: the decoded feed is cached per adapter, like one snapshot run.
func (e *feedEnv) adapter() *Adapter {
	a, err := New(e.dsn)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { a.Close() })
	return a
}

func (e *feedEnv) changed(table string, pk ...string) ([]adapters.ChangedRow, int64, error) {
	return e.adapter().FetchRowsChangedSinceVersion(e.ctx, table, pk, 0)
}

func keysOf(rows []adapters.ChangedRow, pk string) (present, deleted []string) {
	for _, r := range rows {
		k := common.Normalize(r.PrimaryKey[pk])
		if r.Deleted {
			deleted = append(deleted, k)
		} else {
			present = append(present, k)
		}
	}
	sort.Strings(present)
	sort.Strings(deleted)
	return
}

func eq(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

func TestFeedReportsInsertUpdateDeleteAndNetEffect(t *testing.T) {
	e := newFeedEnv(t)
	e.exec(`insert into loans values (1,'a',10),(2,'b',20),(3,'c',30),(4,'d',40),(5,'e',50)`)
	e.exec(`update loans set amount = 11 where id = 1`)
	e.exec(`update loans set amount = 12 where id = 1`) // two updates of the same row: one entry
	e.exec(`delete from loans where id = 2`)
	e.exec(`delete from loans where id = 3`)
	e.exec(`insert into loans values (3,'c-again',33)`) // deleted then re-inserted: present, not deleted
	e.exec(`insert into loans values (9,'tmp',1)`)
	e.exec(`delete from loans where id = 9`) // inserted and deleted inside the window: reported deleted (the engine ignores unknown keys)

	rows, lsn, err := e.changed("public.loans", "id")
	if err != nil {
		t.Fatal(err)
	}
	present, deleted := keysOf(rows, "id")
	if !eq(present, []string{"1", "3", "4", "5"}) || !eq(deleted, []string{"2", "9"}) {
		t.Fatalf("present=%v deleted=%v", present, deleted)
	}
	if lsn <= 0 {
		t.Fatalf("version %d", lsn)
	}
	for _, r := range rows {
		if r.Deleted {
			if r.Data != nil {
				t.Fatalf("a delete carries data: %+v", r)
			}
			continue
		}
		if r.Data == nil || common.Normalize(r.Data["id"]) != common.Normalize(r.PrimaryKey["id"]) {
			t.Fatalf("row %+v", r)
		}
	}
	// the CURRENT content is what is returned, not an intermediate one
	for _, r := range rows {
		if common.Normalize(r.PrimaryKey["id"]) == "1" && common.Normalize(r.Data["amount"]) != "12.00" {
			t.Fatalf("row 1 amount %v", r.Data["amount"])
		}
		if common.Normalize(r.PrimaryKey["id"]) == "3" && common.Normalize(r.Data["client"]) != "c-again" {
			t.Fatalf("row 3 client %v", r.Data["client"])
		}
	}
	// other tables are not mixed in
	if other, _, _ := e.changed("public.pairs", "a", "b"); len(other) != 0 {
		t.Fatalf("pairs got %d rows", len(other))
	}
}

func TestFeedPrimaryKeyChange(t *testing.T) {
	e := newFeedEnv(t)
	e.exec(`insert into loans values (1,'a',10)`)
	rows, _, _ := e.changed("public.loans", "id")
	_ = rows
	e.exec(`select pg_replication_slot_advance('findiff_app', pg_current_wal_lsn())`)
	e.exec(`update loans set id = 100 where id = 1`)
	rows, _, err := e.changed("public.loans", "id")
	if err != nil {
		t.Fatal(err)
	}
	present, deleted := keysOf(rows, "id")
	if !eq(present, []string{"100"}) || !eq(deleted, []string{"1"}) {
		t.Fatalf("a key change must delete the old key and add the new: present=%v deleted=%v", present, deleted)
	}
}

func TestFeedKeyTypes(t *testing.T) {
	e := newFeedEnv(t)
	e.exec(`insert into docs values ('550e8400-e29b-41d4-a716-446655440000','x'),('00000000-0000-0000-0000-000000000001','y')`)
	e.exec(`delete from docs where title = 'y'`)
	rows, _, err := e.changed("public.docs", "id")
	if err != nil {
		t.Fatal(err)
	}
	present, deleted := keysOf(rows, "id")
	if !eq(present, []string{"550e8400-e29b-41d4-a716-446655440000"}) || !eq(deleted, []string{"00000000-0000-0000-0000-000000000001"}) {
		t.Fatalf("uuid keys: present=%v deleted=%v", present, deleted)
	}

	// composite key with quotes and a value that looks like syntax
	e.exec(`insert into pairs values (1, 'it''s: a[b]:c', 'v1'), (2, 'plain', 'v2')`)
	e.exec(`update pairs set v = 'v1b' where a = 1`)
	e.exec(`delete from pairs where a = 2`)
	rows, _, err = e.changed("public.pairs", "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("%d rows", len(rows))
	}
	for _, r := range rows {
		a := common.Normalize(r.PrimaryKey["a"])
		switch {
		case a == "1" && !r.Deleted && common.Normalize(r.PrimaryKey["b"]) == "it's: a[b]:c" && common.Normalize(r.Data["v"]) == "v1b":
		case a == "2" && r.Deleted && common.Normalize(r.PrimaryKey["b"]) == "plain":
		default:
			t.Fatalf("unexpected %+v", r)
		}
	}
}

func TestFeedRefusesWhatItCannotDoSafely(t *testing.T) {
	e := newFeedEnv(t)
	// a primary-key type the feed cannot map exactly: refuse (the caller does a full scan)
	e.exec(`insert into bad_pk values ('2026-01-01 00:00:00', 'x')`)
	if _, _, err := e.changed("public.bad_pk", "ts"); !errors.Is(err, adapters.ErrChangeTrackingVersionExpired) || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("timestamp key: %v", err)
	}
	// TRUNCATE: every row is gone, and there is no per-row record of it
	e.exec(`insert into loans values (1,'a',1)`)
	e.exec(`truncate loans`)
	if _, _, err := e.changed("public.loans", "id"); !errors.Is(err, adapters.ErrChangeTrackingVersionExpired) || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("truncate: %v", err)
	}
	// REPLICA IDENTITY NOTHING: deletes arrive without a key
	ok, _ := e.adapter().SupportsChangeTracking(e.ctx, "public.noident")
	if ok {
		t.Fatal("a table with REPLICA IDENTITY NOTHING was reported as supported")
	}
	if ok, _ := e.adapter().SupportsChangeTracking(e.ctx, "public.loans"); !ok {
		t.Fatal("an ordinary table was reported as unsupported")
	}
}

func TestFeedUnavailableWithoutSlotOrWrongLevel(t *testing.T) {
	e := newFeedEnv(t)
	e.exec(`select pg_drop_replication_slot('findiff_app')`)
	_, _, err := e.changed("public.loans", "id")
	if !errors.Is(err, adapters.ErrChangeTrackingVersionExpired) || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing slot: %v", err)
	}
	if ok, _ := e.adapter().SupportsChangeTracking(e.ctx, "public.loans"); ok {
		t.Fatal("supported without a slot")
	}
	// a slot made with another plugin is not ours to read
	e.exec(`select pg_create_logical_replication_slot('findiff_app', 'pgoutput')`)
	if _, _, err := e.changed("public.loans", "id"); err == nil || !strings.Contains(err.Error(), "plugin") {
		t.Fatalf("wrong plugin: %v", err)
	}

	if dsn := os.Getenv("FINDIFF_TEST_PG_NOLOGICAL"); dsn != "" {
		a, _ := New(dsn)
		defer a.Close()
		if _, _, err := a.FetchRowsChangedSinceVersion(e.ctx, "public.x", []string{"id"}, 0); err == nil || !strings.Contains(err.Error(), "wal_level") {
			t.Fatalf("wal_level=replica: %v", err)
		}
	}
}

func TestAdvanceReleasesWalAndKeepsLaterChanges(t *testing.T) {
	e := newFeedEnv(t)
	e.exec(`insert into loans values (1,'a',1),(2,'b',2)`)
	a := e.adapter()
	rows, lsn, err := a.FetchRowsChangedSinceVersion(e.ctx, "public.loans", []string{"id"}, 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %d", err, len(rows))
	}
	e.exec(`insert into loans values (3,'c',3)`) // arrives after the version we will confirm

	// peeking does not consume: a second reader still sees the first two
	if again, _, _ := e.changed("public.loans", "id"); len(again) != 3 {
		t.Fatalf("a peek consumed the feed: %d rows", len(again))
	}
	if err := a.AdvanceChangeFeed(e.ctx, lsn); err != nil {
		t.Fatal(err)
	}
	after, _, err := e.changed("public.loans", "id")
	if err != nil {
		t.Fatal(err)
	}
	present, _ := keysOf(after, "id")
	if !eq(present, []string{"3"}) {
		t.Fatalf("after confirming up to the earlier version only the later change must remain, got %v", present)
	}
	// advancing to a position already passed is harmless
	if err := a.AdvanceChangeFeed(e.ctx, lsn); err != nil {
		t.Fatalf("re-advance: %v", err)
	}
	if lag, err := a.ChangeFeedLagBytes(e.ctx); err != nil || lag < 0 {
		t.Fatalf("lag %d %v", lag, err)
	}
}

func TestEverythingTheFeedRunsPassesTheReadOnlyGuard(t *testing.T) {
	for _, q := range []string{
		`SELECT data FROM pg_logical_slot_peek_changes($1, NULL, $2)`,
		`SELECT slot_name::text, end_lsn::text FROM pg_replication_slot_advance($1, $2::pg_lsn)`,
		`SELECT pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)::bigint FROM pg_replication_slots WHERE slot_name = $1`,
		`SELECT * FROM "public"."loans" WHERE "id" IN ($1, $2)`,
	} {
		if err := readonlyCheck(q); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
}

func TestSlotNameConvention(t *testing.T) {
	cases := map[string]string{"app": "findiff_app", "My-DB.prod": "findiff_my_db_prod", strings.Repeat("x", 100): "findiff_" + strings.Repeat("x", 55)}
	for in, want := range cases {
		if got := slotNameFor(in); got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
}
