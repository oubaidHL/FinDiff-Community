# FinDiff v1.2.2

> **Docker image:** `oubaidhl/findiff:1.2.2` (also `:latest`), linux/amd64 and linux/arm64. The same version is also at `ghcr.io/networkini/findiff:1.2.2`.

**This is a security update. Administrators should update.**

## Update

```bash
docker compose pull
docker compose up -d
```

Your data is kept. Coming from 1.2.0 or 1.2.1, read the two points below; most installations have nothing to prepare. **Coming from 1.1.1 or older**, read "Before you update" further down first.

- **Open share requests:** a request whose recipient is not one plain email address can no longer be approved. Reject it and ask for a new one.
- **Folder destinations for dumps:** if a destination uses `..` in "Folder inside" to reach another folder, copies to it fail after the update. Edit the destination and enter the real folder as its path.

## Security

- A share request accepts only one plain email address as its recipient, such as `name@example.com`. This is checked when the request is made and again when it is approved.
- A folder destination refuses a "Folder inside" that leads out of the chosen folder with `..`.
- Files attached to the AI Copilot are stored under a number. Their name is no longer part of the path on disk.
- The library that handles web addresses (chi) is updated to 5.4.0.

## Fixed

- An alert mail is also sent when the label or the name of a table contains a line break.
- A file with a very long name can be attached to the AI Copilot.

## New

- The About page shows build details, has a button that copies them for a bug report, and links to the release notes.

---

# FinDiff v1.2.1

> **Docker image:** `oubaidhl/findiff:1.2.1` (also `:latest`), linux/amd64 and linux/arm64. The same version is also at `ghcr.io/networkini/findiff:1.2.1`.

**FinDiff is now open source, under the AGPL-3.0.** The source code is at https://github.com/NETWORKINI/FinDiff. The older tags in that repository hold documentation only.

- The About page shows the licence and links to the source code of the version you run.
- The image contains the licence texts, in `/usr/share/licenses/findiff`.
- The browser tab shows the FinDiff logo.
- Code contributions are welcome, see `CONTRIBUTING.md`.

Nothing changes in how FinDiff works or in its saved data. Coming from 1.2.0, there is nothing to prepare:

```bash
docker compose pull
docker compose up -d
```

**Coming from 1.1.1 or older**, read "Before you update" below first.

---

# FinDiff v1.2.0

**Docker image:** `oubaidhl/findiff:1.2.0` (also `:latest`), linux/amd64 and linux/arm64.

This version closes security holes, makes the recorded changes reliable and finishes several features. **Everybody should update.**

## Update

Read "Before you update" below first, then:

```bash
docker compose pull
docker compose up -d
```

Your data is kept. FinDiff brings its own database up to date at the first start.

## Before you update

**Do you open FinDiff from another computer?** The Docker files and commands we give now open port 8080 only on the computer FinDiff runs on. If you take the new `docker-compose.yml` or the new `docker run` command, change `127.0.0.1:8080:8080` back to `8080:8080`, and put HTTPS in front of it (a reverse proxy). If you keep your own file and only pull the new image, nothing changes: your port setting stays as it is. We advise the new setting to everybody who opens FinDiff only on the same computer or through a proxy on it.

**Make dumps of some large tables again.** A dump made by 1.1.1 can lack rows of a table with more than 2,000 rows and one of the key columns listed in point 11, or hold rows twice, although it says "succeeded".

1. **Make a backup first.** Settings → Backup → *Download backup*, or stop FinDiff and copy its data folder. Keep your `FINDIFF_MASTER_KEY` with it. There is no way back to 1.1.1 without that backup. The downloaded file does not hold the dump files or the attachments of the AI Copilot; copy the data folder if you need them. To go back, stop FinDiff, put the file back in the data folder (`/data` in the container) as `findiff.db`, delete `findiff.db-wal` and `findiff.db-shm` next to it, and start `oubaidhl/findiff:1.1.1` with the same key.
2. **The first scan reads every watched table completely**, also tables that are normally read in part. It takes longer than usual, once. Changes made while FinDiff was stopped are reported.
3. **Switched-off columns are now really ignored.** In 1.1.1 a column whose *Monitored* box was not ticked was still reported. That stops now. After the update a message lists these columns for editors and administrators: tick a column again if you want to see its changes.
4. **Behind a proxy without https**, set `FINDIFF_PUBLIC_URL` to the address people type in their browser. Without it, signing in can be refused; the message says so.
5. **Old history is archived before it is deleted.** This is on unless you turned it off. The zip files are in the `exports` folder of the data folder, hold real values from your databases, and are never deleted by FinDiff. Watch the disk space, or turn it off in Settings. A folder such as `./exports` now always means a folder inside the data folder. Without Docker, older zip files may lie in the folder FinDiff was started from: they stay there and are not in the list.
6. **Data-quality rules now run once a day** on the watched database, and send an alert when a rule starts to fail.
7. **If you change the address of your AI provider, enter its key again.** The same goes for the secret of a mail server, a storage or a single sign-on provider.
8. FinDiff's data files can now only be read by the account that runs FinDiff. If a backup program uses another account, give it access.
9. **Table names set through the API need their schema.** On MySQL, MariaDB and Oracle a table that was added through the API as `rates` instead of `shop.rates` is no longer scanned; System Health says so. Add it again in Schema Manager. Tables added in the app are not affected.
10. **MySQL and MariaDB tables with a FLOAT column in their key start with a new copy**, because 1.1.1 stored such keys rounded. Changes made to them while FinDiff was stopped are not reported; System Health names each table.
11. **The first scan completes tables that 1.1.1 read only in part.** With some kinds of key columns 1.1.1 skipped rows of tables with more than 5,000 rows, so changes to those rows were never reported, and some rows were reported as deleted although they were there. These are the key columns:
    - SQL Server: `VARCHAR` and `CHAR` with a `SQL_…` collation (the default of a server in US English), `DATETIME`, `DECIMAL`, `NUMERIC`, `MONEY`, `SMALLMONEY`, `TIME`, `SQL_VARIANT`
    - MySQL and MariaDB: `ENUM`, `SET`; on MariaDB also `BIT`, as a precaution: we saw no lost rows with it
    - Oracle: dates and times, `BINARY_FLOAT` and `BINARY_DOUBLE`, and on a server with the sorting rules of a country also texts and numbers
    - SQLite: a date that is not the last column of the key

    The first scan adds the missing rows to the copy. They are not reported as new, because FinDiff cannot tell which of them are. Only on SQLite, rows of a day that is not in the old copy at all are reported as new. System Health names each table and the number of rows. With a `DECIMAL`, `NUMERIC` or `TIME` key on SQL Server every scan of 1.1.1 failed, so nothing before the first scan is in the history.

## Security

- AI Copilot chats are private to the person who wrote them. Chats from before the update are visible to administrators only.
- FinDiff reads only tables that are in the table list of a database. Schema Manager names older entries outside that list, with a button to switch them off.
- Importing a dump is stricter: FinDiff builds missing tables itself from the definitions in the dump. Parts it does not know are left out and named in the log.
- Passwords and webhook addresses no longer appear in System Health. The first start removes them once from the messages that 1.1.1 stored. Backups made before still hold them. If a Slack or Teams message ever failed to send, or an Oracle, MySQL or PostgreSQL address was refused, replace that webhook or password.
- Sign-in and share-link codes are better protected against guessing. Changing your password signs out your other sessions.
- Better protection against other websites and against oversized requests. Libraries and the Docker image are updated.

## Changes are recorded exactly

- A scan that fails, is stopped or is killed no longer loses changes. Two scans at once no longer report rows as deleted.
- Fixed: missed or wrong values for several column types of SQL Server, MySQL and Oracle, tables with unusual keys, equal rows in tables without a key, and very large changes.
- After reading a whole table, FinDiff compares the number of rows it read with the number in the table. If rows are missing it reads the table once more in another way, and it never reports a row as deleted that it only failed to read. A dump is checked in the same way. If rows are missing and it cannot get them, for example because several rows have the same key, it fails with a message instead of saying "succeeded".
- Adding or removing a column no longer reports every row as changed.
- Drift View names the tables it could not compare, instead of counting them as identical.
- A server that stops answering no longer blocks scans. System Health shows skipped and stuck scans.

## New and finished

- **Schema Manager:** choose per table what a scan reads and how often; watch all tables with one click.
- **Row history:** every recorded change of one row.
- **Archives:** download them in Settings (administrators).
- **Expected changes:** an alert when an announced change did not happen.
- **Databases:** take the password from a file or an environment variable; extra connection options such as TLS.
- **Dumps:** a schedule can start at a time you choose.
- **Mapping import:** reads French Excel files and keeps groups.

## Easier to use

- Empty screens say what to do next, and errors are shown.
- The timeline and Drift View show changes as clear pairs of column and value.
- Deleting asks first. Every page fits a phone and works with the keyboard. French and English are complete.
- An AI Copilot answer stays in its own conversation when you open another one.

## Good to know

- Scans of only the changed rows by a date or number column, or by Oracle SCN, cannot see deleted rows. FinDiff therefore also reads the whole table once every 20 scans (or fewer); deletions appear then.
- A table with a dot in its name cannot be watched.
