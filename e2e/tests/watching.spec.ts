// SPDX-License-Identifier: AGPL-3.0-only

import { join } from 'node:path'
import { expect, test, type Page } from '@playwright/test'
import { context, events, login, selectDatabase, sqlite } from './helpers'

// One test per screen for watching many tables: scan settings, watch all, row history, archives,
// connection fields, the first run of a dump, and the notice after the upgrade.
const ctx = context()
const NAME = 'e2e-many'
const source = join(ctx.dataDir, '..', 'many.db')
const store = join(ctx.dataDir, 'findiff.db')

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ request }) => {
  sqlite(source, `drop table if exists rates; drop table if exists fees; drop table if exists log;
    create table rates(id integer primary key, rate real, updated_at datetime); insert into rates values (1, 1.5, '2026-01-01 10:00:00');
    create table fees(id integer primary key, fee real); insert into fees values (1, 2);
    create table log(what text); insert into log values ('start');`)
  expect((await request.post('/api/auth/login', { data: ctx.admin })).ok()).toBeTruthy()
  const all = await (await request.get('/api/databases')).json()
  if (!all.some((d: { name: string }) => d.name === NAME)) {
    const made = await request.post('/api/databases', { data: { name: NAME, engine_type: 'sqlite', connection_string: source, snapshot_interval_seconds: 86400 } })
    expect(made.ok()).toBeTruthy()
  }
})

async function open(page: Page, link: string) {
  await login(page, ctx.admin.username, ctx.admin.password)
  await page.getByRole('link', { name: link, exact: true }).click()
}

async function openTables(page: Page) {
  await open(page, 'Schema Manager')
  await listTables(page)
}

async function listTables(page: Page) {
  await selectDatabase(page, NAME)
  await page.getByRole('button', { name: 'Scan', exact: true }).click()
}

async function scanNow(page: Page) {
  await open(page, 'Diff Timeline')
  await selectDatabase(page, NAME)
  await page.getByRole('button', { name: 'Snapshot now' }).click()
}

test('watches all listed tables at once', async ({ page }) => {
  await openTables(page)
  await page.getByRole('button', { name: 'Watch 3 more tables' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Watch', exact: true }).click()
  const dbs = await (await page.request.get('/api/databases')).json()
  const id = dbs.find((d: { name: string }) => d.name === NAME).id
  await expect
    .poll(async () => {
      const tables = await (await page.request.get(`/api/databases/${id}/table-mappings`)).json()
      return tables.filter((t: { is_monitored: boolean }) => t.is_monitored).length
    })
    .toBe(3)
  await expect(page.getByRole('button', { name: /^(Watch \d|Saving)/ })).toHaveCount(0) // nothing left to add
})

test('keeps the scan settings of a table', async ({ page }) => {
  await openTables(page)
  await page.getByText('rates', { exact: true }).first().click()
  await page.getByLabel('What to read').selectOption('watermark')
  await expect(page.getByRole('button', { name: 'Save scan settings' })).toBeDisabled() // no column yet
  await page.getByLabel('Column that grows with each change').selectOption('updated_at')
  await page.getByLabel('How often').selectOption({ label: 'Every day' })
  await page.getByRole('button', { name: 'Save scan settings' }).click()
  await expect(page.getByText('Saved. The next scan uses these settings.')).toBeVisible()

  await page.reload()
  await listTables(page)
  await page.getByText('rates', { exact: true }).first().click()
  await expect(page.getByLabel('What to read')).toHaveValue('watermark')
  await expect(page.getByLabel('Column that grows with each change')).toHaveValue('updated_at')
  await expect(page.getByLabel('How often')).toHaveValue('86400')
  await expect(page.getByText(/A change made in that column between two scans is then not reported/)).toBeVisible()
})

test('shows the history of one row, where a row can be recognised', async ({ page }) => {
  await scanNow(page)
  // The brackets matter: the empty page also says "first snapshot", before the scan is done.
  await expect(page.getByText(/\(first snapshot\)/)).toHaveCount(3)
  sqlite(source, "update rates set rate = 3, updated_at = '2026-01-02 10:00:00'; insert into log values ('later');")
  await page.getByRole('button', { name: 'Snapshot now' }).click()
  await expect(events(page, 'UPDATE')).toHaveCount(1)
  sqlite(source, "update rates set rate = 4, updated_at = '2026-01-03 10:00:00';")
  await page.getByRole('button', { name: 'Snapshot now' }).click()
  await expect(events(page, 'UPDATE')).toHaveCount(2)

  await expect(events(page, 'INSERT').first()).toContainText('log')
  await expect(events(page, 'INSERT').first().getByRole('button', { name: 'Row history' })).toHaveCount(0)
  await events(page, 'UPDATE').first().getByRole('button', { name: 'Row history' }).click()
  const dialog = page.getByRole('dialog', { name: 'History of this row' })
  await expect(dialog.getByRole('listitem')).toHaveCount(2)
  await expect(dialog).toContainText('1.5')
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
})

test('offers the archive of deleted history for download', async ({ page }) => {
  sqlite(store, `pragma busy_timeout = 5000; update diff_events set detected_at = '2020-01-01 00:00:00 +0000 UTC' where table_name = 'log';`)
  await open(page, 'Settings')
  await expect(page.getByLabel('Export directory')).toHaveValue('exports')
  await page.getByRole('button', { name: 'Delete old history now' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete old history' }).click()
  await expect(page.getByRole('heading', { name: 'Archives' })).toBeVisible()
  const download = page.waitForEvent('download')
  await page.locator('a[href*="/settings/retention/archives/"]').first().click()
  expect((await download).suggestedFilename()).toMatch(/^findiff-diff-events-.*\.zip$/)
})

test('builds a connection from single fields', async ({ page }) => {
  await open(page, 'Databases')
  await page.getByRole('button', { name: 'Add database' }).first().click()
  await page.getByLabel('Name', { exact: true }).fill('e2e-fields')
  await page.getByLabel('Engine').selectOption('postgres')
  await page.getByLabel('Host').fill('db.example.test')
  await page.getByLabel('Username').fill('reader')
  await page.getByLabel('Password').fill('${file:db_password}')
  await page.getByLabel('Database', { exact: true }).last().fill('bank')
  const sent = page.waitForRequest((r) => r.url().endsWith('/api/databases') && r.method() === 'POST')
  await page.getByRole('button', { name: 'Add database' }).last().click()
  expect((await sent).postDataJSON().connection_string).toContain('reader:${file:db_password}@db.example.test:5432/bank')
  await expect(page.getByRole('cell', { name: 'e2e-fields' })).toBeVisible()
})

test('plans the first run of a scheduled dump', async ({ page }) => {
  await open(page, 'Dumps')
  await page.getByRole('tab', { name: 'Schedules' }).click()
  await page.getByRole('button', { name: 'New schedule' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Name').fill('nightly')
  await dialog.getByLabel('Database').selectOption({ label: `${NAME} (sqlite)` })
  await dialog.getByLabel('First run').fill('2099-01-02T03:15')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText('nightly')).toBeVisible()
  await expect(page.getByText(/1\/2\/2099, 3:15/)).toBeVisible()
})

test('tells once which columns were switched off before the upgrade', async ({ page }) => {
  sqlite(store, `pragma busy_timeout = 5000; update app_settings set value = '[{"database":"prod","table":"rates","column":"touched_by"}]' where key = 'notice_unticked_columns';`)
  await login(page, ctx.admin.username, ctx.admin.password)
  const notice = page.getByRole('region', { name: 'Switched-off columns are now really ignored' })
  await expect(notice).toContainText('prod · rates: touched_by')
  await notice.getByRole('button', { name: 'I have read this' }).click()
  await expect(notice).toHaveCount(0)
  await page.reload()
  await expect(page.getByRole('link', { name: 'Dashboard' })).toBeVisible()
  await expect(notice).toHaveCount(0)
})
