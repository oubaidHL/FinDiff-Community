// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package adapters_test

import (
	"context"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters/postgres"
)

// A SELECT-only role must still see primary and foreign keys. information_schema
// hides constraints on tables where the role holds nothing beyond SELECT, so
// the adapter reads pg_catalog instead; this runs the real role to prove it.
func TestPostgresReadOnlyRoleSeesKeys(t *testing.T) {
	admin := rawSQLOpen(t, "pgx", "postgres://postgres:findiff@localhost:5433/findiff_demo?sslmode=disable")
	ctx := context.Background()
	for _, q := range []string{
		`DROP ROLE IF EXISTS fd_ro_probe`,
		`CREATE ROLE fd_ro_probe LOGIN PASSWORD 'probe'`,
		`GRANT USAGE ON SCHEMA public TO fd_ro_probe`,
		`GRANT SELECT ON ALL TABLES IN SCHEMA public TO fd_ro_probe`,
	} {
		if _, err := admin.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `REVOKE ALL ON ALL TABLES IN SCHEMA public FROM fd_ro_probe`)
		_, _ = admin.ExecContext(ctx, `REVOKE USAGE ON SCHEMA public FROM fd_ro_probe`)
		_, _ = admin.ExecContext(ctx, `DROP ROLE IF EXISTS fd_ro_probe`)
	})

	var visible int
	if err := admin.QueryRowContext(ctx, `SELECT count(*) FROM pg_constraint WHERE contype = 'f'`).Scan(&visible); err != nil || visible == 0 {
		t.Skipf("no foreign keys in the dev database (%v)", err)
	}

	a, err := postgres.New("postgres://fd_ro_probe:probe@localhost:5433/findiff_demo?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	fks, err := a.GetForeignKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(fks) != visible {
		t.Errorf("read-only role sees %d foreign key column(s), want %d", len(fks), visible)
	}
	meta, err := a.GetMetadata(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pks := 0
	for _, tb := range meta {
		for _, c := range tb.Columns {
			if c.IsPrimaryKey {
				pks++
			}
		}
	}
	if pks == 0 {
		t.Error("read-only role sees no primary keys")
	}
}
