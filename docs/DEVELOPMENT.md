# Developing FinDiff

FinDiff is one Go program (`backend/`) with a React interface (`frontend/`) built into it. Its own data
is in one SQLite file. The browser tests are in `e2e/`.

| Folder | What is in it |
|---|---|
| `backend/cmd/findiff` | Start of the program |
| `backend/internal/adapters` | One adapter per database engine, all behind the read-only guard in `internal/readonly` |
| `backend/internal/diffengine` | Scans and the comparison of rows |
| `backend/internal/api` | HTTP routes, roles, audit log |
| `backend/internal/store` | FinDiff's own SQLite database and its migrations |
| `frontend/src/pages` | One file per screen; texts in English and French are in `frontend/src/i18n` |

How the features behave is in [REFERENCE.md](REFERENCE.md). How to send a change is in
[CONTRIBUTING.md](../CONTRIBUTING.md).

## Running locally

Backend (needs the Go version named in `backend/go.mod`):
```
export FINDIFF_MASTER_KEY=$(openssl rand -base64 32)
export FINDIFF_ADMIN_USERNAME=admin
export FINDIFF_ADMIN_PASSWORD=changeme
cd backend && go run ./cmd/findiff
```

Frontend (dev server proxies `/api` to `localhost:8080`):
```
cd frontend && npm install && npm run dev
```

Seeded test databases:
```
docker compose -f docker-compose.dev.yml up -d
```

Note for local frontend dev: the WebSocket-powered live Diff Timeline needs
`ws: true` on the `/api` proxy entry in `frontend/vite.config.ts` — Vite's
proxy doesn't forward WebSocket upgrade requests on a plain string target,
which silently breaks the live feed (it falls back to "Reconnecting…"
forever) without any error in the console.

## Demo data

`docker/seed/postgres/init.sql` (with the same tables for the other engines) seeds a small "digital lending platform" —
realistic enough to show off every feature at once, not just a couple of
throwaway tables:

- **Loan Origination**: `tbl_loans`, `tbl_loan_payments`, `tbl_loan_status_history`
- **Risk & Compliance**: `tbl_risk_tiers`, `tbl_credit_checks`, `tbl_compliance_flags`
- **Pricing & Rates**: `tbl_param_rates`, `tbl_fee_schedule`
- **`tbl_audit_log`**: deliberately standalone (no PK, no FK) to demonstrate
  the diff engine's no-PK fallback and stay out of every suggested group

Each module is its own self-contained foreign-key cluster (no FKs *between*
modules), so "Suggest Groups" in Schema Manager finds exactly three distinct
groups plus one correctly-ungrouped table.

`docker/scripts/demo_setup.py` wires all of this up against a running
FinDiff instance in one shot — registers the database, runs Suggest Groups
and creates the three groups with sensible names, maps every table with a
business label, takes a baseline snapshot, applies a batch of realistic
changes across all three modules (a rate change, a loan approval, a new
payment, a resolved compliance flag, a removed fee, a new credit check), and
takes a second snapshot so Diff Timeline has real INSERT/UPDATE/DELETE
events to look at immediately:

```
docker compose -f docker-compose.dev.yml up -d postgres
export FINDIFF_ADMIN_PASSWORD=<your admin password>
python3 docker/scripts/demo_setup.py
```

Safe to re-run — existing registrations/groups/mappings are reused, and it
always includes one freshly-randomized change so there's something new to
see in Diff Timeline each time. For Drift View, register a second database
pointing at a differently-seeded schema (or run the mutations against one
copy but not another) and compare the two.

## Testing

```
cd backend
go test ./...                                    # unit tests, no external dependencies
docker compose -f ../docker-compose.dev.yml up -d  # all 5 engines
go test -tags=integration ./internal/adapters/... -v   # scale-engine tests against live containers
# random changes compared with what FinDiff reports; SQLite is part of the normal `go test ./...`.
# Use an empty test database: the tables accounts and other_table are dropped and made again.
# FINDIFF_TEST_PG_LOGICAL, FINDIFF_TEST_MYSQL_SRC, FINDIFF_TEST_MSSQL, FINDIFF_TEST_ORACLE = connection string
FINDIFF_TEST_SEED=7 FINDIFF_TEST_ROUNDS=200 go test -tags=integration -run RealEngines ./internal/diffengine -v
```

The integration suite is fully self-seeding (each test creates and reuses
its own fixture tables) and safe to re-run.

## End-to-end tests

`e2e/` holds a Playwright smoke test of the real product: it builds the Go binary with the built UI embedded (in a temp copy, so your tree is untouched), starts it on a throwaway data directory with a seeded SQLite file, and drives it in a browser: wrong and right login, the first-run tour, adding the database, mapping a table, the baseline snapshot, an UPDATE and a DELETE showing on the Diff Timeline, an unchanged snapshot staying quiet, and the viewer role (no mutation controls, and the server answers 403).

```bash
cd frontend && npm ci && npm run build   # once; the e2e reuses frontend/dist
cd ../e2e && npm ci
npm test                                  # uses your installed Google Chrome
E2E_CHANNEL= npm run install:browser && E2E_CHANNEL= npm test   # or the bundled Chromium
```

Needs Go, Node and the `sqlite3` CLI. In CI it is the `e2e` job (Chromium installed there; the report and traces are kept as an artifact when it fails).

## Production build

```
make build            # builds the interface, puts it into the Go program: bin/findiff
docker build -t findiff .   # the container image
```

`make build` reports its version as `dev`. The Docker build writes the number from the file `VERSION`
into the program.

## Licences

New source files start with `SPDX-License-Identifier: AGPL-3.0-only` in a comment. A new dependency must
have a licence that is compatible with AGPL-3.0 (MIT, BSD, ISC, Apache-2.0 and MPL-2.0 are). After
changing dependencies, run `make licenses`: it writes `THIRD_PARTY_LICENSES` again, which is part of the
Docker image.

## Making a release

1. Change the number in `VERSION` and in `FINDIFF_VERSION` in the `Dockerfile` (the build stops when they differ).
2. Update `RELEASE_NOTES.md` and "What's new" in the `README.md`.
3. Build the image once for amd64 and arm64, test it, and push that same image to Docker Hub.
4. Push the tag `v<version>`. The workflow `release-image.yml` then builds the image from the same source
   and pushes it to `ghcr.io/networkini/findiff`.
5. Last, update `latest.json` on findiff.fr. From then on, installations show the update notice.
