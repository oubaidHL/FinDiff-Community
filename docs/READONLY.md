# Read-only guarantees

FinDiff is a read-only observability tool: it must never write to a monitored
database. This is enforced in two independent layers, deliberately not just one:

1. **In-process statement guard** (`backend/internal/readonly`). Every query an
   adapter builds is checked before it reaches the driver: it must be a single
   `SELECT`/`WITH` statement, with no write/DDL keywords and no smuggled second
   statement via comments or semicolons. See `guard_test.go` for the adversarial
   cases this defends against.
2. **Database-level privilege** (operator responsibility). When connecting FinDiff
   to a real monitored database, create a dedicated login/role with `SELECT`-only
   grants on the schemas you want monitored, and use that account's credentials
   in FinDiff's connection string. This way, even a bug in FinDiff's own code
   cannot result in a write — the database itself refuses it.

Treat (1) as defense-in-depth, not the primary control. (2) is what you should
actually rely on in production.

Engine-specific notes:
- **Postgres**: `GRANT CONNECT ON DATABASE ... ; GRANT USAGE ON SCHEMA ... ; GRANT SELECT ON ALL TABLES IN SCHEMA ... TO findiff_reader;`
- **MySQL/MariaDB**: `GRANT SELECT ON dbname.* TO 'findiff_reader'@'%';`
- **MSSQL**: add the login to the `db_datareader` role on each database FinDiff should see.
- **Oracle**: `GRANT SELECT ANY TABLE TO findiff_reader;` (or per-schema grants for tighter scope).

The Statistics page needs a few more read rights on Oracle and MySQL/MariaDB, listed in
[REFERENCE.md](REFERENCE.md#optimizer-statistics). They give no way to gather, lock or flush statistics.
On MySQL 8 the page sends one fixed statement that is not a `SELECT`:
`SET SESSION information_schema_stats_expiry = 0`. It changes the session of FinDiff only, and keeps the server
from storing what FinDiff reads there.
