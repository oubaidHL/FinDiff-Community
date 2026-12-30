# FinDiff reference

How each part of FinDiff works, for administrators and developers. To install FinDiff, start with the
[README](../README.md) and [DEPLOYMENT.md](DEPLOYMENT.md). To work on the code, see [DEVELOPMENT.md](DEVELOPMENT.md).

- [Operations: health probes and metrics](#operations-health-probes-and-metrics)
- [Roles and permissions](#roles-and-permissions)
- [Security notes for hosting](#security-notes-for-hosting)
- [Audit log](#audit-log)
- [Backup and restore](#backup-and-restore)
- [Alerting: channels, rules, batching and digests](#alerting-channels-rules-batching-and-digests)
- [Schema (DDL) change detection](#schema-ddl-change-detection)
- [Two-factor authentication (TOTP)](#two-factor-authentication-totp)
- [Anomaly detection](#anomaly-detection)
- [Optimizer statistics](#optimizer-statistics)
- [Scheduled drift checks](#scheduled-drift-checks)
- [Reviewing changes: acknowledge, assign, comment, link a ticket](#reviewing-changes-acknowledge-assign-comment-link-a-ticket)
- [AI Copilot: streaming answers](#ai-copilot-streaming-answers)
- [AI daily summary](#ai-daily-summary)
- [Accessibility and small screens](#accessibility-and-small-screens)
- [Keeping database passwords out of FinDiff](#keeping-database-passwords-out-of-findiff)
- [What happens when a column is added or dropped](#what-happens-when-a-column-is-added-or-dropped)
- [Monitoring coverage check](#monitoring-coverage-check)
- [Dumps: export, import, schedules and sharing](#dumps-export-import-schedules-and-sharing)
- [Scheduled compliance reports](#scheduled-compliance-reports)
- [Data quality rules](#data-quality-rules)
- [Scan settings per table](#scan-settings-per-table)
- [History: retention, archives and one row](#history-retention-archives-and-one-row)
- [Single sign-on (OpenID Connect)](#single-sign-on-openid-connect)
- [Oracle: system schemas are left out](#oracle-system-schemas-are-left-out)

## Operations: health probes and metrics

- `GET /api/livez` — liveness (process is serving). `GET /api/readyz` — readiness (local store answers). Both unauthenticated, for Docker/Kubernetes probes.
- `GET /api/metrics` — Prometheus text format. **Disabled (404) unless `FINDIFF_METRICS_TOKEN` is set**; then it requires `Authorization: Bearer <token>`. Example scrape config:

  ```yaml
  scrape_configs:
    - job_name: findiff
      metrics_path: /api/metrics
      authorization: { credentials: "<FINDIFF_METRICS_TOKEN>" }
      static_configs: [{ targets: ["findiff:8080"] }]
  ```

  Exposed: `findiff_up`, `findiff_monitored_databases{state}`, `findiff_diff_events_24h{change_type}`, `findiff_diff_events_unexpected_24h`, `findiff_scan_runs_24h{result}`, `findiff_scan_duration_avg_seconds_24h`, `findiff_scan_rows_scanned_24h`, `findiff_last_scan_timestamp_seconds`, `findiff_app_events_1h{severity}`, `findiff_http_requests_total{code}`, `findiff_scrape_errors`. The `*_24h` / `*_1h` series are gauges computed from FinDiff's own history at scrape time (retention pruning means they are not monotonic counters). Suggested alert: `time() - findiff_last_scan_timestamp_seconds > 3600`.

## Roles and permissions

Every account has one of three roles, enforced server-side (HTTP 403 otherwise) and mirrored in the UI by hiding controls the server would reject.

| Role | Can do |
|---|---|
| **viewer** | Read stored history (diff events, system events, mappings, groups, expected changes, reports, CSV export), use the AI Copilot. Cannot change anything or run queries against monitored databases. |
| **editor** | Viewer + run snapshots, connection tests and metadata scans, integrity and drift checks, edit mappings/groups/expected changes, import mapping templates, AI auto-profile. |
| **admin** | Editor + manage users and roles, add/edit/delete monitored databases, and change instance settings (alert channels, retention, AI provider). |

New accounts default to **viewer**. Accounts that existed before roles were introduced were migrated to **admin** (they previously had full powers). The bootstrap `admin` account always stays an admin, nobody can change their own role, and the last admin cannot be demoted. Role changes take effect immediately on the user's existing session and are logged to System Health.

**Copilot conversations are private** to the person who started them, also from administrators. Conversations from before this rule have no known owner; only administrators can still open those. Deleting a user deletes their conversations and attached files.

## Security notes for hosting

- Put FinDiff behind HTTPS and set `FINDIFF_PUBLIC_URL`; the session cookie is then sent over HTTPS only. `docker-compose.yml` publishes port 8080 on `127.0.0.1` only. A proxy on the same machine (`http://127.0.0.1:8080`) or in the same Docker network (`http://findiff:8080`) reaches it; for a proxy on another machine, change that line to the address the proxy uses, for example `"192.0.2.10:8080:8080"`.
- The browser loads everything (fonts included) from FinDiff itself; a content security policy blocks other sites, and requests to change something that come from another site are refused. Another port of the same host counts as another site. Behind a proxy that changes the `Host` header, plain HTTP needs `FINDIFF_PUBLIC_URL`, or signing in is refused.
- Changing a password signs out every other session of that user. Five wrong sign-ins for a name from one address start a growing lockout.
- Stored secrets are never sent to a new address: when you change the server or port of a mail channel or storage destination, the address of an alert service or of single sign-on, or the AI provider or its address, enter the secret again.
- FinDiff only reads tables in the scanned table list of a database, even when its login may read more. A mapping of any other name is refused and not scanned. Still give that login only the rights it needs.
- The data directory is readable only by the account that runs FinDiff; an existing folder is corrected at start where the system allows it. `findiff.db` holds copies of monitored rows and the webhook addresses unencrypted: protect its backups like the databases themselves.

## Audit log

Admins can see who changed what in FinDiff itself under **Audit log** (distinct from the Diff Timeline, which records changes in the *monitored* databases). Every mutating API call (POST/PUT/PATCH/DELETE) is recorded by a middleware — actor, method, route pattern, URL parameters, HTTP status and the JSON request body — so new endpoints are covered automatically. Downloads of an archive of old changes are recorded as well, because an archive holds real values. Denied attempts (403) are recorded too and filterable as *Denied*.

- Secrets are redacted before storage: any JSON field whose name contains `password`, `secret`, `token`, `key`, `credential`, `connection`, `authorization`, `url` or `dsn` is stored as `[REDACTED]`.
- Not recorded: AI Copilot conversations (content, not configuration), logout, multipart uploads (no body captured), unauthenticated requests (failed logins are in System Health).
- The log stores the *new* values submitted, not the previous ones, and is not pruned by retention.

## Backup and restore

All FinDiff state (users, mappings, settings, snapshots, change history, audit log) lives in one SQLite file, `findiff.db` in `FINDIFF_DATA_DIR`.

- **Back up:** *Settings → Backup → Download backup* (admin), or `GET /api/admin/backup` with an admin session. It uses SQLite `VACUUM INTO`, so it is a consistent snapshot taken while FinDiff keeps running, and the copy is integrity-checked before it is sent.
- **Restore:** stop FinDiff, put the backup file at `$FINDIFF_DATA_DIR/findiff.db` (delete any stale `findiff.db-wal` / `findiff.db-shm` next to it), start FinDiff with the **same `FINDIFF_MASTER_KEY`**. Migrations bring an older backup up to date automatically. The master key is not in the backup — without it the stored database connection strings cannot be decrypted, so keep it somewhere separate and safe.
- Not included: dump files (`$FINDIFF_DATA_DIR/dumps`), archives of old changes (`exports`) and Copilot attachments (`ai_uploads`, 30-day retention by default). Back those folders up separately if you need them.
- The file contains password hashes and encrypted connection strings; store it like a credential.

## Alerting: channels, rules, batching and digests

**Channels** (Settings → Alert Channels): Slack, Teams, SMTP, generic HTTP, **PagerDuty** (Events API v2 routing key) and **Opsgenie** (API key; set an endpoint for the EU region). PagerDuty/Opsgenie keys are stored encrypted and never sent back to the browser; leaving the field blank when editing keeps the saved key. PagerDuty uses the dedup key `findiff:<environment>:<table>` and Opsgenie the same value as its alias, so repeated alerts for a table update one incident instead of paging again.

**Batching.** One alert goes out per table per scan, not per changed row: a 60-row update is one Slack/Teams/SMTP/PagerDuty/Opsgenie message with per-change-type counts and up to 10 examples ("…and N more"). The generic HTTP channel keeps its documented one-request-per-event payload by default so existing receivers don't break; tick *One request per batch* to receive a single `FINDIFF_CONFIG_CHANGED_BATCH` document (`{event, environment, count, events[]}`) instead.

**Expected changes** (declared windows) never alert, unless a matching rule has *Also alert for expected changes*. This is a change from earlier versions, which alerted for them too; they remain visible in the Diff Timeline.

**Alert rules** (Settings → Alert rules) route changes to specific channels. A rule matches on database, table names, table groups and change types (any value within a field, all fields together; an empty field matches anything) and lists the channels it sends to (none = all enabled channels).
- No rules at all: every unexpected change goes to every enabled channel.
- Rules exist: a change goes only to the channels of the enabled rules it matches; one matching no enabled rule is not sent. Disabling every rule therefore silences alerting — disable channels if that is what you mean.

**Digests.** A channel set to *Daily digest* receives nothing immediately; alerts are queued and sent as one summary every day at 08:00 (server time) or on demand with *Send digests now*. Queued alerts are removed only after a successful send, so a failed delivery is retried at the next run.

## Schema (DDL) change detection

Each scan already reads the database's structure; FinDiff now compares it with the last stored baseline and records tables added/dropped, columns added/dropped, column type changes and primary-key changes. See them under **Diff Timeline → Schema changes** (`GET /api/databases/{id}/schema-changes`). Changes are also sent through your alert channels as one batched alert, using the kind (e.g. `COLUMN_DROPPED`) as the change type, so alert rules can target them.

- The first scan after upgrading only stores the baseline; nothing is reported for it.
- Only name, type and primary-key membership are tracked (that is all the adapters expose uniformly). Nullability, defaults, indexes and constraints are not.
- A rename is reported as a drop plus an add.
- Schema changes are never treated as "expected changes".

## Two-factor authentication (TOTP)

Any user can turn on 2FA under **Settings → Two-factor authentication**: scan the QR code with an authenticator app (Google/Microsoft Authenticator, 1Password, Authy…), confirm with a code, and save the 8 one-time **recovery codes** shown once.

- Sign-in becomes two steps. The password step returns a short-lived challenge and **no session**; only a valid code (or recovery code) turns it into one. A challenge dies after 5 wrong codes or 5 minutes.
- Standard RFC 6238 (HMAC-SHA1, 6 digits, 30 s, ±1 step for clock drift). A code is accepted **once**: a code that just worked cannot be replayed, and the code used to confirm enrolment cannot be reused to sign in.
- Wrong codes count toward the same lockout as wrong passwords (see login rate limiting); the failure counter is deliberately not reset by a correct password alone.
- The secret is stored encrypted with `FINDIFF_MASTER_KEY`; recovery codes are stored only as bcrypt hashes. Submitted codes are redacted in the audit log.
- Turning 2FA off requires the password **and** a current code (or recovery code), so a hijacked session can't strip the protection.
- **Lost device and recovery codes:** an admin resets the user's 2FA from *Settings → Users → Reset 2FA* (or `DELETE /api/users/{id}/2fa`); it is audit-logged. The user then signs in with their password and re-enrols. Verify who is asking first — this is the one path that bypasses the second factor. If the *only* admin loses access, restore from a backup or clear the columns directly in `findiff.db`.

## Anomaly detection

Each scan's batch of changes for a table is compared with that table's own history of the last 30 days (changes within 5 minutes of each other count as one batch). Findings appear under **Diff Timeline → Anomalies**, are logged to System Health, and are sent through your alert channels as `ANOMALY_VOLUME_SPIKE` / `ANOMALY_UNUSUAL_HOUR` (so alert rules can route them).

- **Volume spike:** the batch is larger than `median + 5 × scaled-MAD` of the table's earlier batches, and at least 3× the median and at least 25 changes. Needs ≥ 5 earlier batches.
- **Unusual hour:** none of the table's earlier batches started within an hour (circularly, UTC) of this batch's hour. Needs ≥ 8 earlier batches.
- Nothing is flagged until there is enough history; a table with few, irregular changes will rarely be flagged by design. A finding for the same table and kind is suppressed for an hour after it fires.
- Batches that fall inside a declared expected-change window are never flagged.
- The rules are deliberately simple and explainable (each finding states the observed and typical value) rather than a trained model; thresholds are constants in `internal/anomaly`.

## Optimizer statistics

A database plans its queries with statistics about its tables. When the job that gathers them fails, nobody notices until a query gets slow. The **Statistics** page shows, per database, how fresh the statistics are and whether the runs work, and sends an alert when something is wrong. FinDiff only reads: it never gathers, locks or flushes statistics.

FinDiff checks every 6 hours by default; editors can start a check with *Check now*, change the settings, and snooze a problem. Viewers can read everything.

<img src="images/statistics.webp" width="900" alt="Statistics page of an Oracle database with invented data: a failed gather job, locked, missing and stale statistics, and the list of tables">

**What each engine tells**

| Engine | Per table | Past runs |
|---|---|---|
| Oracle 12c and later | Tables, partitions, subpartitions and indexes: last gathered, rows, stale, missing, locked, incremental, rows changed since | Calls of `DBMS_STATS`, failed objects within them, the automatic job, and scheduler jobs that call `DBMS_STATS`: status, duration, error |
| PostgreSQL | Tables and partitions: last analyzed (by hand or by autovacuum), rows, changed rows against the autovacuum threshold, autovacuum switched off for a table | Not kept by the engine |
| SQL Server | Statistics of tables, indexes and columns: last updated, rows, changed rows against the update threshold, incremental, automatic update switched off (`NORECOMPUTE`, or `AUTO_UPDATE_STATISTICS` of the database) | Not shown (SQL Server Agent jobs are not read) |
| MySQL, MariaDB | Tables: last update of the persistent InnoDB statistics, rows, automatic recalculation switched off | Not kept by the engine |
| SQLite | Whether `ANALYZE` was run for each table with an index | Not kept by the engine |

**Rules.** They apply to the tables you watch and to large tables (1,000,000 rows or more). The rules about runs apply to the whole database. All numbers can be changed per database.

| Alert (`change_type`) | When | Default |
|---|---|---|
| `STATS_STALE` | The engine counts the statistics as stale | on, after 48 hours |
| `STATS_MISSING` | Never gathered, although there may be rows. On Oracle an empty table counts when space was set aside for it. On PostgreSQL and SQL Server a small table counts only from the number of rows where the engine would gather by itself | on, after 48 hours (off for SQLite) |
| `STATS_OLD` | Older than this many days. Tables without a known change do not count | 30 days |
| `STATS_LOCKED` | The statistics are locked | on |
| `STATS_AUTO_OFF` | The automatic renewal is switched off for the table or the database (same switch as locked) | on |
| `STATS_GATHER_FAILED` | A run of the last 7 days failed, ran out of time or was stopped, and no later run made up for it | on |
| `STATS_GATHER_SLOW` | The last run took longer than `median + 5 × scaled-MAD` and 3× the median of the runs before it, and more than 5 minutes. Needs 5 earlier runs | on |
| `STATS_NO_RECENT_RUN` | No automatic or scheduled run succeeded in this many hours | 48 hours |

- The 48 hours give the next nightly run the time to repair stale or missing statistics before anybody is told. They count for each partition and index on its own, and start again when the statistics were gathered in between. A partition that gets a problem later is a new alert.
- Each alert says what was seen and what was expected. It is given to your alert channels once per problem; a new failed run is a new problem. As for every alert, a message that a channel did not take is written down under System Health and not sent again. The event is `FINDIFF_STATISTICS`, and alert rules can route it by table and kind. These alerts never open a PagerDuty or Opsgenie incident.
- A **snooze** (1, 7 or 30 days) holds back the alert, not the problem on the page. A problem that is still there when the snooze ends is sent then. The snooze of a problem of the whole database hides no table.
- The descriptions of the problems are in English, in alerts and on the page.

**Good to know about Oracle**

- `DBA_TAB_MODIFICATIONS`, the source of the rows changed since, is only written from memory from time to time by the database. The number can be behind, and a table can become stale a little later than it really is. FinDiff does not call the procedure that flushes it (`DBMS_STATS.FLUSH_DATABASE_MONITORING_INFO`), because that would be a write.
- Scheduler jobs are found when their action, their program or a procedure they call directly uses `DBMS_STATS`. Name other jobs in the settings, as `OWNER.NAME` with `*` for any text. Jobs of `SYS` are left out unless you name them.
- Oracle keeps the list of runs for about a month. FinDiff reads the last 30 days.
- System schemas are left out, as [everywhere](#oracle-system-schemas-are-left-out), also in the list of runs: Oracle's automatic job fails for a few objects of `SYS` every night, and nobody can repair that.
- At most 10,000 tables, 10,000 partitions and 10,000 indexes are read, those with a problem first, and always the tables you watch. The page says when there are more. The other engines have similar limits.

**Good to know about the other engines**

- **SQL Server** renews statistics when a query needs them. The ones it made by itself for a single query (`_WA_Sys_…`) can stay behind for ever when nobody asks again, so they never count as stale, unless their renewal is switched off. Statistics of an index, or made by hand, do count. Columnstore indexes keep no such statistics and are left out.
- **MySQL 8** keeps the sizes and times of tables that a session reads for a day, for all sessions. FinDiff sets `information_schema_stats_expiry = 0` for its own session before it reads them, so nothing is kept.
- **PostgreSQL** is read without waiting for locks on your tables.

**Load.** Only the data dictionary is read, never the rows of a table (on SQLite: at most one row). Databases are checked one after the other, and a check stops after 10 minutes. An Oracle database with 7,600 partitions took less than a second on a small test server. If yours takes much longer, choose a longer interval in the settings.

**Rights.** *Databases → Read-only role SQL* writes these grants for you.

- **Oracle:** `SELECT` on these views, given by `SYS`: `DBA_TAB_STATISTICS`, `DBA_IND_STATISTICS`, `DBA_TABLES`, `DBA_INDEXES`, `DBA_TAB_PARTITIONS`, `DBA_TAB_SUBPARTITIONS`, `DBA_TAB_MODIFICATIONS`, `DBA_TAB_STAT_PREFS`, `DBA_OPTSTAT_OPERATIONS`, `DBA_OPTSTAT_OPERATION_TASKS`, `DBA_AUTOTASK_CLIENT`, `DBA_AUTOTASK_JOB_HISTORY`, `DBA_SCHEDULER_JOBS`, `DBA_SCHEDULER_PROGRAMS`, `DBA_SCHEDULER_JOB_RUN_DETAILS`, `DBA_DEPENDENCIES`. `SELECT_CATALOG_ROLE` works too, but opens the whole data dictionary. `DBA_SCHEDULER_JOBS` and `DBA_SCHEDULER_PROGRAMS` show the code of all jobs: leave them out when a password is written in one, and name the jobs in the settings. FinDiff neither stores nor shows this code. Without the views FinDiff uses the `ALL_` views, which show only the tables the login may read, and the page names what is missing and the grant for it.
- **MySQL, MariaDB:** `SELECT` on `mysql.innodb_table_stats`, for the time of the last update.
- **PostgreSQL, SQL Server, SQLite:** nothing more than reading the tables.

## Scheduled drift checks

On **Drift View → Scheduled checks**, an admin can pair two monitored databases and have FinDiff compare them every 15 min – 24 h (API accepts 5 min – 7 days). The scheduler looks for due checks every minute and runs them one at a time; editors can also *Run now*.

Alerts follow transitions, not runs: **DRIFT_DETECTED** when a difference first appears, **DRIFT_CHANGED** when its content changes, **DRIFT_RESOLVED** when the databases match again, and **DRIFT_CHECK_FAILED** once when a check starts failing (not on every failed run). The same drift persisting is silent. These go through your alert channels and rules (the rule's database filter matches on database A).

- Each run reads every monitored table of **both** databases in full (the same comparison as the manual Drift View), with a 5-minute limit. Use it for configuration tables, not very large ones.
- Only tables mapped as monitored on both sides are compared. A table missing from B is skipped, not reported as drift.

## Reviewing changes: acknowledge, assign, comment, link a ticket

Each event on the Diff Timeline can be worked through a lightweight review flow (editors and admins; viewers see it read-only):

- **Acknowledge / Reopen** an event, or *acknowledge all open changes on the page* in one click. The badge shows who acknowledged it; that name stays put when other fields are edited later, and is cleared on reopen.
- **Assignee**: any FinDiff user. **Ticket**: free text (`CHG-1234`) — shown as a link only when it is an `http(s)://` URL.
- **Comments**: a short thread per event (e.g. who approved the change and why).
- **Filter** by *Open / Acknowledged / Assigned to me* (URL-backed, so a view can be shared). The CSV export includes review status, assignee, ticket and comment count and respects the same filter.

Notes: an event nobody has touched is implicitly *open*. Reviews and comments are deleted with their event (retention pruning or deleting the monitored database). Assigning does not notify the assignee yet — there is no per-user email/channel. Every review action is in the Audit log.

## AI Copilot: streaming answers

Answers appear as the model writes them (Server-Sent Events: `POST /api/ai/conversations/{id}/messages?stream=1`) instead of after a long wait — this matters most for local reasoning models that take minutes. A **Stop** button cancels the request and the model call.

- Streaming is implemented for OpenAI-compatible providers (OpenAI, LM Studio, Ollama, vLLM, custom). Anthropic and Gemini are unchanged: their answer arrives as one piece.
- Only a **complete** answer is saved. If you stop, disconnect, or the provider fails mid-answer, the partial text is discarded and only your question remains.
- Reasoning models' private `reasoning_content` is never shown or stored.
- Behind a reverse proxy, disable response buffering for `/api/` (FinDiff sends `X-Accel-Buffering: no`, which nginx honours; other proxies need their own setting) or the stream will arrive in one block. The non-streaming endpoint is unchanged.

## AI daily summary

**Settings → AI daily summary** (admin) makes the AI Copilot write a short plain-language digest of the last 24 hours of changes for each monitored database and send it through your alert channels. Off by default; needs the AI provider to be configured and enabled.

- **When:** once a day, at the first check (every 10 minutes) after the configured hour (server time). A failed attempt is retried hourly. A database with no changes and no structure changes in the window costs no model call and sends nothing.
- **Where:** chat and email channels and generic HTTP (event `FINDIFF_DAILY_SUMMARY`, text in `changes[0].new_value`). It is **never** sent to PagerDuty/Opsgenie — a morning digest must not open an incident. Digest-mode channels receive it with their next digest.
- **What the model sees:** per-table counts by change type, table-group names, structure changes, detected anomalies, and a sample of the latest changes. **Cell values are withheld by default** (it sees the changed *columns*, not the data); *Include the actual data values* is a separate opt-in because it sends row data to your AI provider every day — prefer a local model for that.
- **Prompt injection:** database values are untrusted text. They are placed in a delimited data block, control characters and delimiter look-alikes are stripped, each value is truncated, and the system prompt tells the model never to follow instructions found in the data. This reduces the risk; it cannot make a model immune, which is another reason values are off by default.
- *Preview* and *Send now* in Settings generate on demand (they do not count as the day's scheduled run).

## Accessibility and small screens

The UI is audited with [axe-core](https://github.com/dequelabs/axe-core) (WCAG 2.0/2.1 A + AA and best-practice rules): every page, in both themes, plus the open states of the add-user modal, the add-database form, the Copilot drawer, the filter panels and the mobile menu — zero violations at the time of writing. axe covers roughly a third of WCAG; it does not replace a manual screen-reader pass, which has **not** been done.

- **Keyboard:** a "skip to content" link is the first tab stop. Modals are `role="dialog"`, `aria-modal`, named by their title, trap <kbd>Tab</kbd>, close on <kbd>Esc</kbd> and return focus to the control that opened them. Closed drawers/menus are `inert`, so hidden links are not in the tab order.
- **Colour:** muted text and the diff colours meet 4.5:1 in light and dark; focus rings are visible in both.
- **Responsive:** below 768px the sidebar becomes a top bar with an off-canvas menu; multi-column forms stack; wide tables scroll inside their own box instead of widening the page. Checked for horizontal overflow at 375, 768 and 1280px on every page.

To re-run the audit, load `axe.min.js` on the page and call `axe.run()`; disable CSS transitions first (`* { transition: none !important }`) or contrast results are computed mid-fade and report false positives.

## Keeping database passwords out of FinDiff

A monitored database's connection string is stored encrypted, but you can avoid storing the password at all by referencing it:

```
postgres://app:${file:app_db_password}@db:5432/app    # file in the secrets directory
postgres://app:${env:FINDIFF_SECRET_APP_PW}@db:5432/app # environment variable
```

References are resolved each time a connection is opened, so rotating the secret needs no change in FinDiff. Works with Docker/Compose secrets (`/run/secrets`), Kubernetes secret volumes and vault-agent files.

- `${file:NAME}`: a plain file name inside `FINDIFF_SECRETS_DIR` (default `/run/secrets`); `/`, `..` and symlinks leaving the directory are refused; a trailing newline is stripped.
- In the database form, type the reference in the password field. A secret with characters such as `/` or `@` works in URL connection strings; one you already percent-encoded by hand keeps working.
- `${env:NAME}`: only variables named `FINDIFF_SECRET_*`. This restriction is deliberate: connection strings are editable by the `editor` role, and an unrestricted reference could read `FINDIFF_MASTER_KEY` back through a connection error.
- An unresolvable reference fails the connection with a message naming the reference (never a value).

TLS to monitored databases is whatever the driver's connection-string options say; FinDiff adds no TLS layer of its own. **Verified against a real PostgreSQL 16 server with TLS and a private CA:** `sslmode=verify-full` (or `verify-ca`) with `sslrootcert=/path/ca.crt` connects over TLS 1.3 and checks the server certificate; a wrong or missing CA is refused; `require` encrypts without verifying the server; `disable` is plaintext. Use `verify-full` with a CA file on the FinDiff host for production. MySQL (`tls=true`, `tls=skip-verify`) and SQL Server (`encrypt=true`, `TrustServerCertificate=true`) were checked against MySQL 8.4 and SQL Server 2022 with their self-signed certificates: the strict form refuses them, the relaxed one connects. Oracle TLS options (`SSL=true`, wallet) were not exercised. Type such options in *Extra connection options* of the database form, for example `sslrootcert=/path/ca.crt`.

## What happens when a column is added or dropped

An `ALTER TABLE ... ADD/DROP COLUMN` changes every row's hash. FinDiff compares only the columns a row has *both before and after*: if none of those values changed, the row is silently re-baselined (no UPDATE event); if any shared value did change, even in the same scan as the DDL, it is reported as a normal UPDATE. So a schema change no longer floods the timeline (a 95-row table used to produce 95 UPDATEs), and a real edit made at the same time is never hidden. The column change itself appears under *Schema changes*, and a `SNAPSHOT_REBASELINED` system event records how many rows were absorbed, so nothing disappears without a trace. Bytes (GUIDs, files) are compared exactly too. The one case that cannot be decided is a dropped column that held bytes itself, in a table that has other bytes as well: a `VALUES_NOT_COMPARED` warning then names the number of rows.

Limit: rows of a table **without a primary key** are identified by a hash of their content, so after a column change they are new rows by definition and still appear as a DELETE plus an INSERT. Give such tables a primary key (the Data Integrity page flags them).

## Monitoring coverage check

The Data Integrity page also reports gaps in *what you chose to monitor* (`GET /api/databases/{id}/coverage-check`, viewer role):

- **No primary key**: a monitored table without one cannot be diffed reliably row by row.
- **Unmonitored parent**: a monitored table has a foreign key to a table that is not monitored, so changes to the data it depends on go unseen.

Tables you are not monitoring are never reported for lacking a key. The check uses only schema metadata and your monitoring configuration (no extra queries against your data), so it is the same on every engine; it has only been exercised live on SQLite.

## Dumps: export, import, schedules and sharing

The **Dumps** page (admin only) exports databases to portable `.fdump` files, imports them elsewhere, runs both on a schedule, and shares downloads through expiring links. Progress and logs stream live (Server-Sent Events) and are also stored, so closing the tab loses nothing.

**Format.** gzip-compressed NDJSON with typed values (int64 stays exact, binary as base64, times as UTC) and a trailer with row counts; a truncated or corrupted dump is rejected before anything is written. Files live in `<data dir>/dumps`, **encrypted at rest** (chunked AES-GCM keyed from `FINDIFF_MASTER_KEY`, so truncation and tampering are detected). Downloads and share links deliver the plain `.fdump`, which another FinDiff instance can upload and import.

**Export** only reads, through the same read-only adapters as monitoring, so it works on all five engines. Tables are written parents-first; you can export all tables or a selection. A table without a primary key is read in one pass (the log warns about it).

**Import writes to a database**, so it is deliberately hard to do by accident:
- Each database needs its own **write connection** (Dumps → Write access), tested before it is saved and stored encrypted. Without one, import is disabled. The monitoring connection is never used to write. Secret references (`${file:...}`) work here too.
- Loads into **existing tables**, or, with **Create tables that do not exist**, creates the missing ones first from the definitions saved in the dump (see below). Modes: *append*, or *replace* (deletes the loaded tables' rows first; you must type the database name to confirm).
- A **dry run** verifies the whole dump and compares it with the target schema (missing tables or columns, load order) and changes nothing.
- The real import runs in **one transaction**: any error rolls everything back. Postgres sequences are advanced after loading explicit keys.
- Importing into a monitored database will show up as differences in its next snapshot.
- **Import engines: SQLite, PostgreSQL, MySQL/MariaDB, SQL Server and Oracle**, each verified against a real server (3,000 + 2,500 rows with bigints, decimals, dates/timestamps, binary, JSON/text, NULLs and accented text came back identical). Engine specifics: on **SQL Server** explicit keys go into IDENTITY columns automatically and the counter moves on by itself; on **Oracle** identity columns/sequences are *not* advanced after loading explicit keys (that needs DDL, which Oracle commits implicitly and would break the all-or-nothing guarantee; the import log warns), an empty string loads as NULL (Oracle's own rule), and a dump from schema `A` loads into schema `B` when the table names match. Cross-engine import (e.g. Postgres into MySQL) is not supported or tested.

**Schedules.** *Export* every N minutes (min 5) keeping the last K dumps. *Import* refreshes a target from the latest export of another database (e.g. production → staging); a scheduled replace needs the same typed confirmation. The last result of each schedule is shown, and failures appear there.

**Sharing.** An admin creates a link with an expiry (default 24 h, max 7 days) and a download limit (default 1, max 20); revocable at any time. The token is shown once and only its hash is stored. If you enter a **recipient email**, the link is mailed to them and they must also enter a one-time 6-digit code mailed to that address (valid 10 minutes, 5 attempts, resend throttled; after 10 wrong codes in total the link is revoked). This needs an enabled SMTP channel (Settings → Notification channels). Every download is written to the audit log. Set `FINDIFF_PUBLIC_URL` if FinDiff is behind a proxy, so links carry the right address. `FINDIFF_MAX_UPLOAD_GB` (default 10) limits uploads.

**Share requests (approval flow).** Editors cannot see or download dumps, but the *Share requests* page lists dumps as metadata only (database, size, date: no file names or logs) and lets them ask for one, with a required reason and the lifetime/downloads they want. A recipient must be one plain email address, such as `name@example.com`: a name or a comment next to it is refused, also when a request from before 1.2.2 is approved. An administrator decides on *Dumps → Requests*: they can shorten the lifetime or lower the download count but never raise them, and they **cannot approve their own request** (another administrator must). Approval creates the normal share link atomically (two administrators acting at once produce exactly one link). If the request named a recipient, the link goes to that address behind the emailed code; otherwise it is sealed (encrypted) for the requester, who reveals it **once** from their page. The approving administrator never sees it. Requests, decisions and reveals are in the audit log; the link itself is not.

**Creating missing tables (`create_missing`).** An export also saves each table's definition, read from the engine's catalog views (so a SELECT-only role is enough and the read-only guard is untouched). With *Create tables that do not exist* (API `create_missing: true`, also available on import schedules), an import creates the tables the target lacks, loads them, then adds their indexes and foreign keys. Same engine only: the dry run refuses a dump from another engine. What is carried over: column types with length/precision/scale, nullability, defaults, identity/auto-increment, primary and unique keys, check constraints (PostgreSQL, SQL Server, Oracle), secondary indexes and foreign keys. What is not: tablespaces and storage, partitioning, triggers, generated-column expressions (such columns become plain columns because their values come from the dump), functional/columnstore/spatial indexes, user-defined types, and MySQL/MariaDB check constraints. Dumps written before this version carry no definitions, so re-export them first (the dry run says so). A dump may come from someone else, so its definitions are never run as they are: FinDiff reads columns, types, keys, checks and indexes from them and writes its own SQL. A part it does not know, such as a default that calls your own function, is left out, and the dry run and the import log name it. Names are remapped on the way in: Oracle creates tables in the connected user's schema, MySQL/MariaDB in the connected database, PostgreSQL and SQL Server in the dump's schema (which must exist).
- **PostgreSQL and SQL Server** run the `CREATE TABLE` inside the import transaction, so a failure leaves nothing behind. **MySQL, MariaDB and Oracle commit DDL implicitly**, so the tables are created first and **dropped again if the load fails** (the log says so). Indexes and foreign keys of new tables are added after the data; where DDL is not transactional an index that cannot be built is reported as a warning, not undone. Serial/identity columns are created `GENERATED BY DEFAULT AS IDENTITY` so explicit keys load; PostgreSQL and SQL Server advance the counter as before, and for **tables Oracle creates** the identity is moved past the loaded keys (`START WITH LIMIT VALUE`, so unlike existing Oracle tables no manual step is needed).
- Verified against real PostgreSQL 16, MySQL 8.4, MariaDB 11.8, SQL Server 2022 and Oracle Free 23ai: the target was empty, and after the import its data, column types and primary keys equalled the source, a sequence/identity insert worked, and a second import (replace) into the now-existing tables worked. A load forced to fail after table creation left PostgreSQL and SQL Server untouched and had MySQL and Oracle drop what they had created.

**Anonymising a dump.** To hand a dump to an editor or any external party, tick *Anonymise personal data* in the export (or the export schedule) and pick a template and/or add rules. Values are replaced while the dump is written, so the original data never reaches the file. Rules are `table` + `column` glob patterns (comma-separated, `*` allowed, case-insensitive) with one action each: `fake` (a realistic deterministic value: name, first/last name, email, phone, IBAN, company, city), `hash` (same shape and length as the original, so it fits the column), `mask` (keep the last N characters), `null`, `fixed` or `keep`. The first matching rule wins, so a `keep` rule exempts a column from a broader one. Equal inputs give equal outputs inside one export, so foreign keys still match; integer hashing is a bijection, so a hashed key never collides. Each export uses its own random salt, kept nowhere, so a pseudonym cannot be recomputed or matched across dumps. `null`, `fixed` and `mask` are refused on primary-key columns. NULLs stay NULL. Dates are shifted by up to a year. Templates (Dumps → Templates, API `/api/anonymization-templates`) are named rule sets, applied by id at export time, so a schedule picks up later edits; a template used by a schedule cannot be deleted. A built-in *Personal data* template matches common column names (email, phone, iban, names, passwords/tokens, birth dates, ...). Review before sharing: *Review what will be hidden* lists every table and the action each column gets (and warns about tables where nothing is hidden), and shows five real sample rows before and after. The dump header records `anonymized` and the template name, and the jobs list shows an *Anonymised* badge. Not a formal anonymisation guarantee: free-text columns that happen to contain personal data need their own rule.

**Sending dumps to storage you control.** Dumps → Storage holds saved *destinations*: an S3-compatible bucket (AWS S3, Cloudflare R2, MinIO, Backblaze B2, Wasabi: set the endpoint, tick path-style for self-hosted servers), Azure Blob Storage (account + key + container), an SFTP server (password or unencrypted private key; this covers most NAS devices) or a folder path (a mounted share: in Docker, mount it as a volume; the *Folder inside* must stay in it, so `..` that leads out is refused). Pick one or several in an export or an export schedule, or use *Copy to storage* on a finished dump (a `send` job with its own log). Files land in `<folder>/<database>/<database>-<UTC time>[-anonymised].fdump`, copied decrypted, as a download would be, so they import anywhere: choose a private location and anonymise the dump if the place is shared. Settings and secrets are stored encrypted with `FINDIFF_MASTER_KEY` and never returned by the API (the form shows *unchanged*). A destination is saved only after a real test (write, list, delete a probe file); SFTP host keys are pinned on the first save and a changed key stops the transfer. *Keep the newest N* per database applies retention at the destination (needs delete rights). A failed copy never loses the dump: it stays in FinDiff, the job log says what failed, the destination shows its last error and a `DUMP_UPLOAD_FAILED` system event is raised. A destination used by a schedule cannot be deleted. Everything here is admin-only and audit-logged. API: `/api/dump-destinations`, `/api/dump-destinations/test`, `POST /api/dump-jobs/{id}/send`, and `destinations` (ids) in the export body or schedule options. Verified against the real AWS SDK (in-process S3 server, including multipart), an in-process SSH/SFTP server, Azurite (`FINDIFF_TEST_AZURE_ENDPOINT`) and a folder. Not included: client-side encryption with a passphrase, resumable uploads, SSE/KMS options, SFTP keys with a passphrase.

**Dashboard.** One call (`GET /api/dashboard?days=7|14|30`) feeds the page, so it no longer downloads a thousand events per database to count them in the browser. It shows: key figures (databases and how many need attention, changes in 24h with the trend against the 24h before, schema changes and anomalies, last export for administrators); a *Needs attention* list ordered by severity (database never scanned or not scanned for 3 intervals (min 10 min), failed scans in 24h, anomalies, failed dump jobs, failing dump schedules and storage destinations, pending share requests); the activity chart for all databases or one; the most changed tables; a health card per database (Healthy, Warning, Failing, Paused) with a daily sparkline; the latest changes; a dumps panel (running, failed, stored size, storage status, last export per database, with an *Anonymised* badge); and recent system events. Paused databases are never flagged. Dump, schedule and storage information is only sent to administrators. It refreshes every minute while the tab is visible and works on phones.

**Version and update notices.** The release number lives in `VERSION` (stamped into the binary by the Dockerfile; a plain `go build` reports `dev`). The sidebar shows it next to the user name and **About → Version** shows it with the latest release, its notes, the update commands and when it was last checked (administrators can *Check now*). The server reads `https://findiff.fr/latest.json` (`{version, released, notes, url}`) 30 seconds after start and then every 12 hours (`GET /api/version`, admin `POST /api/version/check`). When it is newer, administrators get a banner (dismissible per release), everyone sees *Update to x.y.z* in the sidebar. Privacy: one plain GET, `User-Agent: FinDiff/<version>`, no identifier or data; `FINDIFF_UPDATE_CHECK=false` disables it (the app then never mentions updates), `FINDIFF_UPDATE_URL` points it at a mirror. A failed check keeps the last known answer and shows the error; only http(s) links from the manifest are shown; a `dev` build is never told to update.

**Upgrading from an older image (1.1.1).** Since 1.1.0 the server runs as an unprivileged user (uid 10001), but volumes created by older images belong to root, which made the container exit with `attempt to write a readonly database`. The image's entrypoint now starts as root only to repair the ownership of `/data` (it walks the tree only when something in it is not owned by the FinDiff user, so a normal start is instant), then drops privileges with `su-exec` before running FinDiff. `docker run --user 10001` skips both steps. If the chown is not allowed (some NFS exports), it warns and tells you to make the folder writable for uid 10001. Verified: a root-owned named volume, a fresh volume, `--user 10001`, and a root-owned bind mount all start and serve `/api/livez` as the `findiff` user.

Not included yet: cross-engine type mapping.

## Scheduled compliance reports

Settings → *Scheduled compliance reports* (admin) emails the compliance PDF automatically. Pick a database, **weekly** (a weekday) or **monthly** (day 1 to 28), an hour in **UTC**, and recipients. Each run covers the previous full period: for weekly, the 7 whole days before the run (midnight to midnight); for monthly, the previous calendar month. Consecutive reports therefore never overlap or leave a gap, and the period is always the one the schedule was due for, even if the server was down and sent it late. The PDF is attached to the email (subject and filename carry the period). A period with no changes is still sent: it is evidence of absence.

Needs an enabled SMTP channel (the same one used for alerts); creating a schedule without one is refused with a clear message. A failed send is shown on the schedule and the schedule moves on to its next period rather than retrying every minute. *Send now* sends the current period immediately without moving the cadence. Not included: posting to chat channels (Slack/Teams webhooks cannot carry a file), and time zones other than UTC.

## Data quality rules

Data Integrity → *Data quality rules* lets you define checks on your own data, per database (editor role; viewers can see results):

- **Unique**: no duplicate values for one column or a combination of columns. Rows with a NULL in the key are ignored (two NULLs are not duplicates in SQL).
- **Required**: no NULL values in a column (for columns the schema allows to be NULL but your business does not).
- **Range**: a numeric column stays within a minimum and/or maximum. NULLs are not out of range.

Rules run once a day for every active database, and when you press *Run checks*, and show how many violations were found. A rule that cannot run (for example its table was dropped) shows **Could not run**, never a pass. Everything is a read-only `COUNT` through the same adapters as monitoring. Table and column names are matched against the live schema before they are ever put into SQL, so request text is never executed; range bounds are inserted as formatted numbers only. Verified on SQLite, PostgreSQL 16, MySQL 8.4, SQL Server 2022 and Oracle Free 23 (same rule set, same counts on all five).

When a daily run finds a rule that newly fails or can no longer run, FinDiff sends one alert per database through your channels and alert rules (`change_type` is `QUALITY_RULE_FAILED`). A rule that stays broken is not announced again, and these messages never open a PagerDuty or Opsgenie incident.

## Scan settings per table

Schema Manager → a mapped table → *How this table is scanned* (editor role):

- **What to read**: the whole table, only the changed rows by a date or number column, or the change feed of the engine (Oracle SCN, SQL Server Change Tracking, PostgreSQL logical replication, MySQL/MariaDB binlog). Only the choices that work on the engine are shown. Changing it makes the next scan a full one.
  - *By a date or number column* and *by Oracle SCN* cannot see deleted rows, nor changes that leave the column as it was. These are found by the next whole read: after 20 scans at the latest, unless changed through the API (`full_reconcile_every_n_runs`). The change feeds name every changed row, deleted ones included.
  - The table is also read whole once after a column was added, dropped, or switched on or off.
- **How often**: the interval of the database, or an own one for this table (60 seconds to 30 days). *Snapshot now* always scans every monitored table; it goes on when the browser is closed, for one hour at most.
- *Watch N more tables* above the table list starts watching every table shown that is not watched yet. Search first to pick only some.
- The *Monitored* tick of a column: an unticked column is left out of the stored rows, the history, the alerts and the drift comparison. Key columns always count. The first scan after a column is switched on or off takes over its values without reporting them.

## History: retention, archives and one row

- Changes older than the retention window are deleted every night. They are first written to a zip (CSV and JSON, with the review status, assignee, ticket and comments of each change) in `$FINDIFF_DATA_DIR/exports`; if that fails, nothing is deleted. Admins can download the archives in Settings → Log Retention, choose another folder, or turn the archive off. The archives hold real values from your databases: protect the folder like the database itself. They are never deleted by FinDiff.
- *Row history* on a change in the Diff Timeline lists every recorded change of that one row.
- An expected change is marked expired when its window has ended and the tables were then scanned without finding it. This is announced through your alert channels (`change_type` is `EXPECTED_CHANGE_MISSED`).

## Single sign-on (OpenID Connect)

Settings → *Single sign-on* (admin) lets people sign in with your identity provider (Okta, Azure AD / Entra, Keycloak, Google, Auth0, Dex, anything that publishes `/.well-known/openid-configuration`). It uses the **Authorization Code flow with PKCE** and a confidential client.

**Set up**
1. At your provider, create an OIDC web application and register the **redirect URI** shown on the settings page (`https://<your-host>/api/auth/oidc/callback`). Set `FINDIFF_PUBLIC_URL=https://<your-host>` if FinDiff runs behind a proxy, so that address is exactly what is sent.
2. Enter the issuer URL, client ID and client secret, use *Test discovery*, tick *Enable*, save. A "Sign in with …" button appears on the login page; password login keeps working beside it (keep the bootstrap admin as a break-glass account).

**Accounts and roles**
- *Create an account on first sign-in* is optional. Without it only people who already have a linked account can sign in.
- **Roles from groups:** map provider groups to `admin` / `editor` / `viewer` (the highest match wins). The provider then decides the role at every sign-in. With no mapping, new accounts get the default role and you manage roles in FinDiff. Add the `groups` scope if your provider needs it, and set the claim name if it is not `groups`.
- *Allowed email domains* only admits **verified** emails from those domains.
- *Link to an existing local account by verified email* is **off by default**. Linking by email is the classic account-takeover route (anyone who can register the address at the provider would become that user), so it needs a verified email *and* your explicit opt-in. An unverified email never links.
- SSO accounts have an unusable random password: they can only sign in through the provider. Two-factor authentication is the provider's job for them; FinDiff's own TOTP applies to local accounts.

**What is enforced** (tested against a strict mock provider and a real Dex server): `state` bound to the browser by an encrypted, authenticated, 10-minute cookie; PKCE `S256` (a code stolen into another browser is useless); `nonce`; ID-token signature, issuer, audience and expiry; single-use codes; the provider's text is never shown (the login page only displays a fixed set of error codes); the client secret is stored encrypted and never returned.

Not included: LDAP, SAML, single logout, and refresh-token handling (sessions are FinDiff's own 24-hour sessions).

## Oracle: system schemas are left out

The Oracle adapter lists tables from every schema it can see except those Oracle itself maintains (`ALL_USERS.ORACLE_MAINTAINED = 'Y'`: `SYS`, `SYSTEM`, `XDB`, `LBACSYS`, `MDSYS`, …) and recycle-bin objects. Before this, Schema Manager and "export all tables" would have walked the whole data dictionary.
