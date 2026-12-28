# Installing and running FinDiff

How to install FinDiff for real use, configure it, back it up and update it. For a first try, the
[quick start](../README.md#quick-start) is enough.

- [Opening FinDiff to other computers](#opening-findiff-to-other-computers)
- [Preparing a production deployment](#preparing-a-production-deployment)
- [Trying it in a dev/throwaway environment](#trying-it-in-a-devthrowaway-environment) and [building from source](#building-from-source)
- [Configuration reference](#configuration-reference)
- [Scaling to very large tables](#scaling-to-very-large-tables)
- [Backups and data safety](#backups-and-data-safety)
- [Updating FinDiff](#updating-findiff)

## Opening FinDiff to other computers

Change `127.0.0.1:8080:8080` to `8080:8080` in your command or compose file, start the container
again, and put HTTPS in front of it with a reverse proxy.

- **The proxy runs on the same computer:** keep `127.0.0.1:8080:8080` and let the proxy forward to
  `http://127.0.0.1:8080`.
- **The proxy runs in the same Docker network:** it uses `http://findiff:8080`. The port line is not
  needed at all.
- **The proxy runs on another computer:** use the address it reaches, for example
  `192.0.2.10:8080:8080`.

Set `FINDIFF_PUBLIC_URL` to the address people type.

If you only pull a new image, your own port setting stays as it is.

## Preparing a production deployment

1. **Generate and store the master key.**
   ```bash
   openssl rand -base64 32
   ```
   Keep this in your secrets manager (Vault, AWS Secrets Manager, a
   Kubernetes `Secret`, etc.) and inject it as `FINDIFF_MASTER_KEY`. Treat
   it with the same care as a database root password — anyone with it and
   access to FinDiff's data directory can decrypt every stored connection
   string.

2. **Create a dedicated read-only role on every database you plan to
   monitor**, and use those credentials — not an admin/superuser account —
   when registering the database in FinDiff. This gives you a real,
   database-enforced safety net on top of FinDiff's own read-only guard.

   ```sql
   -- PostgreSQL example
   CREATE ROLE findiff_reader WITH LOGIN PASSWORD '...';
   GRANT CONNECT ON DATABASE your_db TO findiff_reader;
   GRANT USAGE ON SCHEMA public TO findiff_reader;
   GRANT SELECT ON ALL TABLES IN SCHEMA public TO findiff_reader;
   ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO findiff_reader;
   ```

3. **Persist the data directory.** FinDiff's own SQLite database (schema
   mappings, diff history, settings, encrypted credentials, AI chat
   history and uploaded files) lives under `/data` inside the container.
   Mount a real named volume or bind mount — never run production on an
   ephemeral filesystem.

4. **Put a reverse proxy with TLS in front of it.** FinDiff does not
   terminate TLS itself; run it behind nginx, Caddy, Traefik, or your
   platform's ingress/load balancer, and only expose HTTPS externally. See
   [Opening FinDiff to other computers](#opening-findiff-to-other-computers).

5. **Set the bootstrap admin account** via `FINDIFF_ADMIN_USERNAME` /
   `FINDIFF_ADMIN_PASSWORD` on first run (only used if no user exists yet
   — safe to leave set on every restart). Change the password immediately
   after first login, and invite named accounts for every other person who
   needs access from **Settings → Users** rather than sharing the bootstrap
   login.

6. **Configure retention** (Settings → Retention, and Settings → AI
   Copilot for chat/upload retention) to a window appropriate for your
   compliance requirements. Old history is written to a zip archive in
   `/data/exports` before it is deleted; the archives hold real values.

7. **Configure alerting** (Settings → Alerts) so changes to critical tables
   reach the right Slack channel, Teams channel, email distribution list,
   or internal webhook receiver.

### Minimal `docker-compose.yml` for production

```yaml
services:
  findiff:
    image: oubaidhl/findiff:latest
    restart: unless-stopped
    ports:
      # Only this computer can open FinDiff. To open it to other computers, change the next line to
      # "8080:8080", and put HTTPS in front of it (a reverse proxy).
      - "127.0.0.1:8080:8080"
    environment:
      FINDIFF_MASTER_KEY: "${FINDIFF_MASTER_KEY}"
      FINDIFF_ADMIN_USERNAME: "${FINDIFF_ADMIN_USERNAME}"
      FINDIFF_ADMIN_PASSWORD: "${FINDIFF_ADMIN_PASSWORD}"
    volumes:
      - findiff_data:/data

volumes:
  findiff_data:
```

Keep `FINDIFF_MASTER_KEY`, `FINDIFF_ADMIN_USERNAME`, and
`FINDIFF_ADMIN_PASSWORD` in a `.env` file (or your secrets manager) that is
never committed to version control.

## Trying it in a dev/throwaway environment

The fastest way to try FinDiff is against a disposable database:

```bash
# 1. Start a throwaway Postgres database for testing, in a network of its own
docker network create findiff-demo
docker run -d --name findiff-demo-db --network findiff-demo \
  -e POSTGRES_PASSWORD=findiff \
  -e POSTGRES_DB=findiff_demo \
  postgres:16

# 2. Start FinDiff, pointed at a local scratch data directory
docker run -d --name findiff-dev --network findiff-demo \
  -p 127.0.0.1:8080:8080 \
  -e FINDIFF_MASTER_KEY="$(openssl rand -base64 32)" \
  -e FINDIFF_ADMIN_USERNAME=admin \
  -e FINDIFF_ADMIN_PASSWORD=devpassword \
  -v findiff_dev_data:/data \
  oubaidhl/findiff:latest
```

Then log in at `http://localhost:8080`, add the throwaway Postgres database
from **Databases → Add database** using host `findiff-demo-db`, port `5432`,
user `postgres`, password `findiff`, database `findiff_demo`,
and scan its schema. (`docker exec -it findiff-demo-db psql -U postgres findiff_demo`
opens a prompt to create tables and rows.) Create a table, insert a few rows, map it in Schema
Manager, trigger a manual snapshot, mutate a row, snapshot again, and watch
the change appear live in the Diff Timeline — a self-contained way to see
every core feature without touching anything real.

When you're done, tear both containers down:

```bash
docker rm -f findiff-dev findiff-demo-db
docker volume rm findiff_dev_data
docker network rm findiff-demo
```

### Building from source

You need Docker only:

```bash
git clone https://github.com/NETWORKINI/FinDiff.git
cd FinDiff
export FINDIFF_MASTER_KEY=$(openssl rand -base64 32)   # keep it: it encrypts stored credentials and dumps
export FINDIFF_ADMIN_PASSWORD='choose-a-strong-one'
docker compose up -d --build        # then open http://localhost:8080 and sign in as admin
```

To work on the code, run the tests or use the demo data, see [DEVELOPMENT.md](DEVELOPMENT.md).

## Configuration reference

All configuration is via environment variables.

| Variable | Required | Default | Purpose |
|---|---|---|---|
| `FINDIFF_MASTER_KEY` | **Yes** | — | Base64-encoded 32-byte key used to encrypt monitored database credentials at rest. FinDiff refuses to start without it. |
| `FINDIFF_ADMIN_USERNAME` | No | — | Username for the bootstrap admin account, created only if no user exists yet. |
| `FINDIFF_ADMIN_PASSWORD` | No | — | Password for the bootstrap admin account. If neither admin variable is set and no user exists, login will fail until you set them and restart. |
| `FINDIFF_PORT` | No | `8080` | Port the HTTP server listens on inside the container. |
| `FINDIFF_DATA_DIR` | No | `/data` in the image, `./data` locally | Where FinDiff's local SQLite store, encrypted credentials, dump files and AI attachment uploads live. Always mount this as a persistent volume. |
| `FINDIFF_PUBLIC_URL` | No | — | The address people use (for example `https://findiff.example.com`). Used in share links and as the single sign-on redirect address. Set it whenever FinDiff is behind a proxy: over plain HTTP, signing in can be refused without it. |
| `FINDIFF_METRICS_TOKEN` | No | unset | Bearer token that enables `GET /api/metrics` for Prometheus. Unset means the endpoint returns 404. |
| `FINDIFF_MAX_UPLOAD_GB` | No | `10` | Largest dump file that can be uploaded, in GB. |
| `FINDIFF_SECRETS_DIR` / `FINDIFF_SECRET_*` | No | `/run/secrets` | Where `${file:NAME}` and `${env:NAME}` references in connection strings are read from, so passwords can stay out of FinDiff. |
| `FINDIFF_UPDATE_CHECK` | No | `true` | Set to `false` to stop FinDiff from checking for new releases. |
| `FINDIFF_UPDATE_URL` | No | `https://findiff.fr/latest.json` | Where the release manifest is read from. Change it only to point at an internal mirror. |

Everything else (alert channels, retention windows, AI provider and model,
upload size limits, per-database snapshot intervals) is configured from the
Settings page inside the app itself, and takes effect immediately without a
restart.

## Scaling to very large tables

FinDiff is built to monitor tables from a few dozen rows up to
multi-terabyte, billion-row tables without unbounded memory or storage
growth on the FinDiff side:

- **Keyset pagination**: every table scan pages through rows by primary
  key rather than loading a whole table into memory, so scanning a huge
  table costs bounded memory regardless of table size.
- **In-database checksum fast path**: on most engines, an unchanged table
  is detected with a single lightweight server-side hash computation and
  zero row data transferred, before any per-row comparison is attempted.
- **State storage that doesn't multiply**: FinDiff keeps one current-state
  row per (database, table, primary key), updated in place, rather than a
  fresh full copy of the table on every snapshot — so storage grows with
  the number of distinct rows, not with the number of snapshots taken over
  time.
- **Incremental scanning** via a watermark column (any engine) or
  engine-native change tracking (Oracle `ORA_ROWSCN`, SQL Server Change
  Tracking) for tables where re-scanning everything every interval isn't
  practical — both are strictly opt-in and read-only.

For very large or very hot tables, we recommend starting with a longer
snapshot interval and, where available, enabling watermark or native
change-tracking scanning from that table's settings in Schema Manager.

## Backups and data safety

FinDiff's own data directory (`FINDIFF_DATA_DIR`, `/data` by default in the
Docker image) contains everything FinDiff knows: schema mappings, full diff
history, encrypted connection credentials, settings, and AI conversation
history/uploads. Back it up like you would any other database:

- Snapshot or back up the volume on a schedule appropriate to your
  retention and compliance requirements.
- Keep `FINDIFF_MASTER_KEY` backed up **separately** from the data
  directory itself (e.g. in your secrets manager) — the encrypted
  connection strings inside the data directory are unrecoverable without
  it.
- FinDiff never modifies the databases it monitors, so restoring a FinDiff
  backup only ever affects FinDiff's own observability history — it has no
  effect on the monitored databases themselves.

## Updating FinDiff

The running version is shown in the sidebar and on **About → Version**. FinDiff reads
`https://findiff.fr/latest.json` shortly after it starts and then twice a day; when a newer
release exists, administrators see a banner with the release notes and everyone sees an
*Update to x.y.z* note in the sidebar. The request is one plain `GET` with a `User-Agent`
that names your version: no account, database, host name or installation id is sent. Set
`FINDIFF_UPDATE_CHECK=false` to turn it off.

To update:

```bash
docker compose pull
docker compose up -d
```

Your data, keys and dumps live in the mounted volume and are kept, and database migrations
run automatically at start. **Before you update from 1.1.1 or older**, read
["Before you update"](../RELEASE_NOTES.md#before-you-update): download a backup from **Settings →
Backup** and keep the same `FINDIFF_MASTER_KEY`; without a backup there is no way back to 1.1.1.
Your own port setting is kept. To pin a release instead of following `latest`, use
the tag, for example `oubaidhl/findiff:1.2.2`. If an update exits with `attempt to write a readonly database`, you are on 1.1.0 with a data
volume made by an older image: pull **1.1.1 or newer**, which repairs the volume's ownership automatically
at start (the server itself still runs as an unprivileged user). Releases are listed under
[Releases](https://github.com/NETWORKINI/FinDiff/releases).
