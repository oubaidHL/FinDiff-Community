<div align="center">

<img src="docs/images/logo.svg" width="88" alt="">

# FinDiff

**Know what changed in your databases. Back them up, anonymise them and share them.**

Self-hosted. Read-only monitoring. One Docker image. PostgreSQL, MySQL, MariaDB, SQL Server, Oracle and SQLite.

[![Latest release](https://img.shields.io/github/v/release/NETWORKINI/FinDiff?label=release&color=1B5A93)](https://github.com/NETWORKINI/FinDiff/releases)
[![Licence: AGPL-3.0](https://img.shields.io/github/license/NETWORKINI/FinDiff?label=licence&color=1B5A93)](#licence)
[![Docker pulls](https://img.shields.io/docker/pulls/oubaidhl/findiff?color=1B5A93)](https://hub.docker.com/r/oubaidhl/findiff)
[![CI](https://img.shields.io/github/actions/workflow/status/NETWORKINI/FinDiff/ci.yml?branch=main&label=CI)](https://github.com/NETWORKINI/FinDiff/actions/workflows/ci.yml)
[![GitHub stars](https://img.shields.io/github/stars/NETWORKINI/FinDiff?style=social)](https://github.com/NETWORKINI/FinDiff)

[Website](https://findiff.fr) · [Watch the demo](https://findiff.fr/#demo) · [Quick start](#quick-start) · [Manual](https://findiff.fr/docs.html) · [Discussions](https://github.com/NETWORKINI/FinDiff/discussions)

<img src="docs/images/tour.webp" width="900" alt="A tour of FinDiff: the dashboard, the Diff Timeline with old and new values, the comparison of staging with production, readable table names, anonymised exports, dumps, and dark mode">

</div>

## Why FinDiff

A rate changes on a Friday afternoon. Three weeks later a customer complains, and somebody asks "who
changed this, and when?" Nobody knows.

Rates, fees, risk tiers and eligibility rules often sit in a few database tables that nobody fully owns.
FinDiff sits **next to** your databases and watches those tables for you:

- **See every change**, row by row, with the old and the new value.
- **Get an alert** in Slack, Teams, by e-mail or on a webhook.
- **Compare environments** and find where staging and production differ.
- **Watch the optimizer statistics**: stale, missing or locked ones, and gather runs that fail.
- **Back up, move and share databases**, with personal data replaced by invented values.
- **Ask the AI Copilot** what happened, with a cloud model or a fully local one.

Your data stays on your own infrastructure, and [monitoring can never write to your databases](#read-only-always).

## Watch the demo

<div align="center">
<a href="https://findiff.fr/#demo"><img src="docs/images/demo-video.webp" width="720" alt="Watch the FinDiff demo video on findiff.fr, 2 minutes 44 seconds"></a>
</div>

## Quick start

You need Docker only. This starts FinDiff on your own computer:

```bash
docker run -d \
  --name findiff \
  -p 127.0.0.1:8080:8080 \
  -e FINDIFF_MASTER_KEY="$(openssl rand -base64 32)" \
  -e FINDIFF_ADMIN_USERNAME=admin \
  -e FINDIFF_ADMIN_PASSWORD="change-this-immediately" \
  -v findiff_data:/data \
  oubaidhl/findiff:latest
```

Open `http://localhost:8080`, sign in, and add your first database under **Databases → Add database**.
No database at hand? Start a [throwaway one](docs/DEPLOYMENT.md#trying-it-in-a-devthrowaway-environment).

> [!IMPORTANT]
> `FINDIFF_MASTER_KEY` encrypts the connection details of your databases. For real use, generate it once and
> keep it in a safe place. If you lose it, the stored connections cannot be read again. To see the key of the
> command above: `docker exec findiff printenv FINDIFF_MASTER_KEY`.

Next steps: [production setup](docs/DEPLOYMENT.md#preparing-a-production-deployment) ·
[opening it to other computers](docs/DEPLOYMENT.md#opening-findiff-to-other-computers) ·
[all settings](docs/DEPLOYMENT.md#configuration-reference) ·
[updating](docs/DEPLOYMENT.md#updating-findiff) ·
[building from source](docs/DEPLOYMENT.md#building-from-source)

## Screenshots

Click a picture to see it in full size. All data in them is invented.

<table>
<tr>
<td width="50%"><a href="docs/images/dashboard.webp"><img src="docs/images/dashboard.webp" alt="Dashboard with changes per day, the most changed tables and the health of each database"></a><br><b>Dashboard</b>: what changed and what needs attention</td>
<td width="50%"><a href="docs/images/diff-timeline.webp"><img src="docs/images/diff-timeline.webp" alt="Diff Timeline: an interest rate went from 3.35 to 3.15"></a><br><b>Diff Timeline</b>: every change, with old and new values</td>
</tr>
<tr>
<td><a href="docs/images/drift-view.webp"><img src="docs/images/drift-view.webp" alt="Drift View: interest rates that differ between production and staging"></a><br><b>Drift View</b>: where two environments differ</td>
<td><a href="docs/images/schema-manager.webp"><img src="docs/images/schema-manager.webp" alt="Schema Manager: the table tbl_param_rates has the readable name Interest rates"></a><br><b>Schema Manager</b>: readable names for raw tables</td>
</tr>
<tr>
<td><a href="docs/images/anonymise.webp"><img src="docs/images/anonymise.webp" alt="Export window with sample rows whose names, e-mails, phones and IBANs are replaced"></a><br><b>Anonymise</b>: check sample rows before you share</td>
<td><a href="docs/images/dumps.webp"><img src="docs/images/dumps.webp" alt="List of dump exports and imports with their status"></a><br><b>Dumps</b>: export, import, schedule and share</td>
</tr>
</table>

## Features

Click a group to open it.

<details>
<summary><b>Schema mapping &amp; documentation</b></summary>

- In-app Schema Manager to map raw `schema.table.column` names to a
  business label, category, and free-text description.
- **Excel/CSV export → fill in → import round-trip**: export a template
  pre-filled with every live column FinDiff can see, hand it to a
  non-technical business owner to fill in offline, then re-import it — every
  row is validated against the live schema before anything is applied, with
  a clear per-row error report for anything unrecognized.
- **Table Groups**: cluster related tables into a named module (e.g. "Loan
  Origination"), with a one-click "Suggest Groups" feature that reads
  foreign keys and proposes groups automatically.

</details>

<details>
<summary><b>Change detection</b></summary>

- Row-level SHA-256 diffing between snapshots — every `INSERT`, `UPDATE`,
  and `DELETE` is detected and recorded with full before/after values.
- Configurable snapshot interval per database, and per table: choose in Schema Manager what a scan
  reads (the whole table, the rows with a newer date or number, or the engine's change feed) and how often.
- **Per-column monitoring**: a column you switch off is left out of history, alerts and drift.
- **Row history**: every recorded change of one row, from any change in the timeline.
- **Live Diff Timeline** over WebSocket — new changes appear in the UI the
  moment they're detected, no page refresh needed.
- Filterable, paginated history: filter by change type, table name, date
  range (and by severity/module/database on the System Health page), with
  a 50/100/500/1000 page-size selector everywhere a list can grow long.

</details>

<details>
<summary><b>Drift &amp; integrity</b></summary>

- **Drift View**: compare two environments (e.g. staging vs. production)
  side by side and see exactly which rows differ.
- **Data Integrity checks**: referential integrity (orphaned foreign keys)
  across all supported engines, plus Oracle-specific invalid PL/SQL object
  detection.

</details>

<details>
<summary><b>Optimizer statistics</b></summary>

- **Statistics page** per database: when the statistics of each table, partition and index were last
  gathered, how many rows changed since, and which are stale, missing or locked.
- **Oracle**: the last `DBMS_STATS` runs, the automatic job and your own scheduler jobs, with status,
  duration and error.
- **Alerts** through your channels for old, stale, missing or locked statistics, runs that fail, time out or
  take much longer than usual, and no run at all. Each problem can be snoozed.
- PostgreSQL, SQL Server, MySQL, MariaDB and SQLite with what each engine knows. FinDiff only reads: it never
  gathers, locks or flushes statistics. [How it works](docs/REFERENCE.md#optimizer-statistics)

</details>

<details>
<summary><b>Dumps: backup, export, import and sharing</b></summary>

- Export a database to an encrypted-at-rest dump file and import it into another database of the **same engine** (PostgreSQL, MySQL, MariaDB, SQL Server, Oracle, SQLite), with live progress and logs, a **dry run** that changes nothing, and **replace** mode that needs you to type the database name.
- Monitoring stays strictly read-only. Importing is a separate, opt-in write path: each database needs its own **write connection** before it can be an import target.
- **Create missing tables** on import from the definitions saved in the dump (types, keys, defaults, identity, indexes, foreign keys), so an empty target can be rebuilt. PostgreSQL, SQL Server and SQLite do it inside the import transaction; MySQL, MariaDB and Oracle commit schema changes immediately, so a failed load drops the tables it created.
- **Schedules** with retention, and **expiring share links** with a download limit and an optional emailed code. Editors can request a share and administrators approve it.
- **Anonymise before sharing**: per-column rules (fake values, hashes, masks, empty), reusable templates, a built-in personal-data template, and a review screen with sample rows. The original values never reach the file.
- **Storage destinations**: copy dumps to S3-compatible storage, Azure Blob, SFTP/NAS or a folder, with remote retention. A failed copy never loses the dump.

</details>

<details>
<summary><b>Access &amp; evidence</b></summary>

- Roles (viewer, editor, administrator), OpenID Connect **single sign-on** with PKCE and group-to-role mapping, **two-factor sign-in**, and an **audit log** of sensitive actions.
- **Data quality rules** (unique, required, numeric range) with real violation counts, checked once a day with an alert when a rule starts to fail, a monitoring-coverage check, and **scheduled compliance reports** (weekly or monthly PDF by email).
- **Exact change feeds** for very large tables: PostgreSQL logical decoding, MySQL/MariaDB binary log, SQL Server Change Tracking and Oracle SCN, opt-in.

</details>

<details>
<summary><b>Alerting &amp; retention</b></summary>

- Alert dispatch to Slack, Microsoft Teams, email (SMTP), or any generic
  HTTP webhook, fired automatically on every detected change.
- **Expected changes**: announce a planned change; you are told when it did not happen.
- Configurable retention window. Old history is written to a zip archive before it is
  deleted (on by default), and administrators can download the archives. FinDiff never
  deletes them: watch the disk space.

</details>

<details>
<summary><b>AI Copilot</b></summary>

- Provider-agnostic: OpenAI, Anthropic Claude, Google Gemini, Ollama, LM
  Studio, or any other OpenAI-compatible endpoint — including fully local
  models with zero data leaving your network.
- **Root-cause chat**: ask natural-language questions about what changed
  and why, reasoning over both data changes and FinDiff's own internal
  health events.
- **Auto-Profile**: AI-suggested business labels/descriptions for unmapped
  columns — always surfaced for review, never auto-applied.
- **Persistent, named and private conversation history** — rename, revisit, and
  continue past conversations, each replaying recent context so follow-up
  questions build on what was already discussed.
- **File uploads**, including PDF text extraction, with a configurable max
  upload size and a clear on-screen indicator of whether a given file's
  content is actually being used by the model.
- **Configurable retention** for AI conversations and their uploaded files
  together (based on last activity, not creation date, so active
  conversations never expire mid-use).
- AI answers are rendered with proper syntax-highlighted code blocks and a
  one-click copy button, and can respond in your chosen UI language.

</details>

<details>
<summary><b>Accounts &amp; UI</b></summary>

- Multi-user accounts with roles: administrators create accounts, and a new
  user is forced through a password change on first login. The built-in `admin` bootstrap
  account and the last remaining account can never be deleted, so an
  instance can never lock itself out.
- Self-service password change for every account.
- Light / dark / system theme, and English / French language — both follow
  your operating system by default, and both are switchable at any time.
- A guided first-run onboarding tour for every genuinely new account.
- A **Dashboard** with a needs-attention list, trends, per-database health cards, an activity chart and a dumps and storage panel.
- A responsive interface that works on phones, and the running version shown in the sidebar and on the About page.

</details>

<details>
<summary><b>Database management</b></summary>

- Full CRUD for monitored databases directly in the UI: add, edit
  (including renaming and pausing), or delete a database registration —
  changes take effect instantly, no restart required.
- Structured, per-engine connection forms (host/port/username/password/
  database, with an Oracle Service Name vs. SID toggle) instead of a single
  error-prone connection-string field.

</details>

## Supported database engines

| Engine | Monitoring | Dumps (export and import) | Notes |
|---|---|---|---|
| PostgreSQL | ✅ | ✅ | Full support, including watermark and checksum fast-path |
| MySQL | ✅ | ✅ | Full support |
| MariaDB | ✅ | ✅ | Full support |
| Microsoft SQL Server | ✅ | ✅ | Includes native Change Tracking integration (opt-in, DBA-enabled) |
| Oracle | ✅ | ✅ | Includes native `ORA_ROWSCN` incremental scanning (opt-in) |
| SQLite | ✅ | ✅ | Supported as a monitored source in addition to being FinDiff's own local store |

## Read-only, always

FinDiff is built so that it is **structurally incapable** of writing to a
database it monitors, not just configured that way by convention:

- Every query FinDiff issues against a monitored database passes through a
  statement guard that only allows `SELECT` statements — anything else
  (`INSERT`, `UPDATE`, `DELETE`, DDL, multi-statement tricks, comment-based
  bypass attempts) is rejected before it ever reaches the driver.
- Where the underlying driver supports it, FinDiff opens the connection in
  a read-only transaction mode as a second, independent layer of
  protection.
- FinDiff never issues schema changes (`ALTER TABLE`, `ALTER DATABASE`)
  against a monitored database. Advanced features that use engine-native
  change tracking (Oracle's `ORA_ROWSCN`, SQL Server's Change Tracking) only
  ever **read** metadata your DBA has already opted into — FinDiff never
  enables them itself.
- As defense-in-depth on top of all of the above, we strongly recommend
  connecting FinDiff with a dedicated, database-level **read-only role**
  (e.g. `GRANT SELECT ONLY` in Postgres/MySQL/MariaDB/MSSQL, a read-only
  profile in Oracle) — so that even a catastrophic bug in FinDiff itself
  would hit a database-level permission wall, not just an application-level
  one.

All of FinDiff's own state — mappings, snapshots, diff history, settings,
AI conversations — lives in its own local SQLite database, entirely
separate from anything it monitors.

**Importing a dump is the one exception, and it is deliberately separate.**
Monitoring and exporting never write. Importing a dump into a database needs a
*second, dedicated write connection* that an administrator configures for that
database on purpose; the monitoring connection is never used to write. Without
it, import is disabled for that database. A dry run changes nothing, and
replacing data needs you to type the database name.

## What's new in v1.2.2

- **This is a security update. Administrators should update.**
- A share request accepts only one plain email address as its recipient.
- A folder destination for dumps refuses a "Folder inside" that leads out of the chosen folder with `..`.
- Alert mails are also sent when a table label contains a line break, and Copilot files may have long names.

Since 1.2.1, FinDiff is open source: the code is in this repository, under the [AGPL-3.0](#licence).

Coming from 1.1.1 or older? Version 1.2.0 closed security holes, so everybody should update. Read
["Before you update"](RELEASE_NOTES.md#before-you-update) first. Everything else is in the
[release notes](RELEASE_NOTES.md).

## Star this repo

If FinDiff helps you, or you like the idea, please **[give it a star ⭐](https://github.com/NETWORKINI/FinDiff)**.
It takes one click at the top of this page, and it helps other people find the project.

## Contributing

Bug reports, ideas, translations and pull requests are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md)
first: code contributions need your agreement to a short [contributor agreement (CLA)](CLA.md).
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) explains how to run the code and its tests.

- 💬 [Ask a question](https://github.com/NETWORKINI/FinDiff/discussions/categories/q-a) or [join the discussions](https://github.com/NETWORKINI/FinDiff/discussions)
- 🐞 [Report a bug](https://github.com/NETWORKINI/FinDiff/discussions/categories/report-a-bug)
- 💡 [Share an idea](https://github.com/NETWORKINI/FinDiff/discussions/categories/ideas)
- 🔒 Found a security hole? Please report it privately: [SECURITY.md](SECURITY.md)

## Documentation

| Document | What is in it |
|---|---|
| [Manual](https://findiff.fr/docs.html) | How to use FinDiff, with pictures |
| [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) | Installing, settings, large tables, backups and updates |
| [docs/REFERENCE.md](docs/REFERENCE.md) | How each feature behaves, roles, health probes and metrics |
| [docs/READONLY.md](docs/READONLY.md) | The read-only guarantees in detail |
| [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) | Working on the code |

The Docker image is on [Docker Hub](https://hub.docker.com/r/oubaidhl/findiff) and, with the same version, at
`ghcr.io/networkini/findiff`.

## FAQ

**Does FinDiff ever write to my database?**
No. See [Read-only, always](#read-only-always)
above. We recommend connecting with a database-level read-only role as an
additional, independent safety net.

**Can I use FinDiff with a fully local/offline AI model?**
Yes. The AI Copilot works with Ollama, LM Studio, or any other
OpenAI-compatible local server — no data has to leave your network unless
you choose a cloud provider instead.

**Is the source code available?**
Yes, in this repository, from version 1.2.1 on, under the [AGPL-3.0](#licence). Tags
up to `v1.2.0` hold documentation only.

**May I use FinDiff in my company?**
Yes, free of charge. Running it unchanged, also for your whole company, asks nothing of
you. If you change it and let other people use it over a network, you must offer them the
source code of your version.

**Can more than one person use the same FinDiff instance?**
Yes. Administrators create accounts under Settings → Users, each with a role
(viewer, editor or administrator). Single sign-on and two-factor sign-in are
available. All users of an instance see the same monitored databases.

**What happens if I lose `FINDIFF_MASTER_KEY`?**
Every monitored database's stored connection details become permanently
unrecoverable — you'd need to re-add each database with a new key. Back
this value up separately from the data directory.

## The story behind it

FinDiff came out of years spent moving between IT consulting engagements,
cloud infrastructure work, and automation projects — the kind of role where
you get dropped into a different company's stack every few months. Across
almost every one of them, the same quiet, dangerous pattern kept showing up:
a handful of database tables nobody fully understood anymore, silently
driving pricing, risk, or eligibility decisions.

It's always some variation of the same story. A table called
`TBL_PARAM_RATES` that everyone is afraid to touch. A rate that got changed
on a Friday afternoon and nobody notices until a customer complains three
weeks later. A compliance team asking "who changed this, and when" and
getting a shrug. An engineer copy-pasting a spreadsheet of "what these
columns mean" that's been stale since the person who wrote it left the
company.

None of this happens because anyone is careless. It happens because there
was never a tool built specifically for this problem — one that sits
between a raw, opaque schema and the business people who actually need to
understand and govern it, without asking anyone to grant it write access to
production.

FinDiff is the answer to that gap: a self-hosted, read-only observability
layer for the configuration tables that quietly run financial products. It
maps raw columns to language a compliance officer or product manager can
read, detects and timestamps every change automatically, and lets an AI
reason over that history when something breaks and someone needs an answer
fast.

— Oubaid HL, Cloud Engineer, IT Consulting & Automation, creator of Termini

[GitHub](https://github.com/oubaidHL) · [LinkedIn](https://www.linkedin.com/in/oubaidhlaimi)

## Licence

Copyright (C) 2026 Oubaid Hlaimi

FinDiff is free software: you can redistribute it and/or modify it under the terms of the GNU Affero
General Public License, version 3 only (AGPL-3.0-only), as published by the Free Software Foundation.
FinDiff is distributed in the hope that it will be useful, but WITHOUT ANY WARRANTY; without even the
implied warranty of MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. The full text is in
[LICENSE](LICENSE).

If you change FinDiff and let people use it over a network, you must offer them the source code of your
version. The address shown on the About page is in `frontend/src/lib/project.ts`.

Third-party parts keep their own licences, see [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES).
