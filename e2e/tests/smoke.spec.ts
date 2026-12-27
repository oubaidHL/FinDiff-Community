// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from '@playwright/test'
import { context, events, login, selectDatabase, sqlite } from './helpers'

const ctx = context()
const DB_NAME = 'e2e-accounts'

// One story, in order: the same journey a new user takes. The tests share one
// server and one database, so they are serial and each builds on the last.
test.describe.configure({ mode: 'serial' })

test('signs in and rejects a wrong password', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username').fill(ctx.admin.username)
  await page.getByLabel('Password').fill('not-the-password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('alert')).toBeVisible()
  await expect(page).toHaveURL(/\/login/)

  await login(page, ctx.admin.username, ctx.admin.password, { tour: true })
  await expect(page).toHaveURL(/\/$/)
})

test('the first-run tour appears once and stays dismissed', async ({ page }) => {
  await login(page, ctx.admin.username, ctx.admin.password, { tour: true })
  await expect(page.getByRole('heading', { name: 'Connect your databases' })).toBeVisible()
  await page.getByRole('button', { name: 'Skip' }).click()
  await expect(page.getByRole('heading', { name: 'Connect your databases' })).toHaveCount(0)

  await page.reload()
  await expect(page.getByRole('link', { name: 'Dashboard' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Connect your databases' })).toHaveCount(0)
})

test('adds the SQLite source as a monitored database', async ({ page }) => {
  await login(page, ctx.admin.username, ctx.admin.password)
  await page.getByRole('link', { name: 'Databases' }).click()
  await page.getByRole('button', { name: 'Add database' }).first().click()

  await page.getByLabel('Name', { exact: true }).fill(DB_NAME)
  await page.getByLabel('Engine').selectOption('sqlite')
  await page.getByLabel('File path').fill(ctx.source)
  await page.getByRole('button', { name: 'Add database' }).last().click()

  await expect(page.getByRole('cell', { name: DB_NAME })).toBeVisible()
})

test('maps the accounts table and takes the baseline snapshot', async ({ page }) => {
  await login(page, ctx.admin.username, ctx.admin.password)
  await page.getByRole('link', { name: 'Schema Manager' }).click()
  await selectDatabase(page, DB_NAME)
  // the table list is read as soon as a database is picked
  await page.getByText('accounts', { exact: true }).first().click()
  await page.getByRole('button', { name: 'Save and watch this table' }).click()
  await expect(page.getByText('Saved. This table is watched.')).toBeVisible()
  await expect(page.getByLabel('Watch this table for changes')).toBeChecked()

  await page.getByRole('link', { name: 'Diff Timeline' }).click()
  await selectDatabase(page, DB_NAME)
  await page.getByRole('button', { name: 'Snapshot now' }).click()
  await expect(page.getByText(/3 rows captured \(first snapshot\)/)).toBeVisible()
})

test('a changed row shows up as an UPDATE on the Diff Timeline', async ({ page }) => {
  sqlite(ctx.source, "update accounts set balance = 999.99 where owner = 'Bob';")

  await login(page, ctx.admin.username, ctx.admin.password)
  await page.getByRole('link', { name: 'Diff Timeline' }).click()
  await selectDatabase(page, DB_NAME)
  await page.getByRole('button', { name: 'Snapshot now' }).click()

  const row = events(page, 'UPDATE')
  await expect(row.first()).toBeVisible()
  await expect(row.first()).toContainText('accounts')
  await expect(row.first()).toContainText(/999\.99/)
  await expect(row.first()).toContainText('Row 2') // which row, not only which table

  // nothing else changed
  await expect(events(page, 'DELETE')).toHaveCount(0)
  await expect(events(page, 'INSERT')).toHaveCount(0)
})

test('a deleted row is reported and an unchanged table is quiet', async ({ page }) => {
  sqlite(ctx.source, "delete from accounts where owner = 'Carol';")

  await login(page, ctx.admin.username, ctx.admin.password)
  await page.getByRole('link', { name: 'Diff Timeline' }).click()
  await selectDatabase(page, DB_NAME)
  await page.getByRole('button', { name: 'Snapshot now' }).click()
  await expect(events(page, 'DELETE').first()).toBeVisible()

  // a second snapshot with no source change adds nothing
  const before = await events(page).count()
  await page.getByRole('button', { name: 'Snapshot now' }).click()
  await expect(page.getByText(/no changes/)).toBeVisible()
  await expect(events(page)).toHaveCount(before)
})

test('an ended session goes to the sign-in page and back to the same place', async ({ page, context: browser }) => {
  await login(page, ctx.admin.username, ctx.admin.password)
  await page.getByRole('link', { name: 'Databases' }).click()
  await expect(page.getByRole('cell', { name: DB_NAME })).toBeVisible()

  await browser.clearCookies()
  await page.getByRole('link', { name: 'System Health' }).click()
  await expect(page.getByText('Your session has ended.')).toBeVisible()
  await page.getByLabel('Username').fill(ctx.admin.username)
  await page.getByLabel('Password').fill(ctx.admin.password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/system-health$/)
})

test('deleting old history asks first', async ({ page }) => {
  await login(page, ctx.admin.username, ctx.admin.password)
  await page.getByRole('link', { name: 'Settings' }).click()
  let pruned = false
  page.on('request', (r) => { if (r.url().includes('/retention/prune')) pruned = true })
  await page.getByRole('button', { name: 'Delete old history now' }).click()
  await expect(page.getByRole('dialog')).toContainText('a zipped copy of the changes is saved first')
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  expect(pruned).toBe(false)
})

test('an unreachable database says why its tables cannot be read', async ({ page }) => {
  await login(page, ctx.admin.username, ctx.admin.password)
  const added = await page.request.post('/api/databases', { data: { name: 'e2e-gone', engine_type: 'postgres', connection_string: 'postgres://ro:x@127.0.0.1:1/none' } })
  const { id } = await added.json()
  await page.getByRole('link', { name: 'Schema Manager' }).click()
  await selectDatabase(page, 'e2e-gone')
  await expect(page.getByRole('alert')).toContainText('Could not read the tables')
  await page.request.delete(`/api/databases/${id}`)
})

test('an unknown address says so', async ({ page }) => {
  await login(page, ctx.admin.username, ctx.admin.password)
  await page.goto('/nowhere')
  await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible()
})

test.describe('viewer role', () => {
  test.beforeAll(async ({ request }) => {
    const login = await request.post('/api/auth/login', { data: ctx.admin })
    expect(login.ok()).toBeTruthy()
    const created = await request.post('/api/users', { data: { username: 'e2e-viewer', temp_password: 'Viewer-pass-123', role: 'viewer' } })
    expect([200, 201, 409]).toContain(created.status()) // 409: already created by a retried run
    // skip the forced first-login password change: this test is about what a viewer can see
    sqlite(`${ctx.dataDir}/findiff.db`, "update users set must_change_password = 0 where username = 'e2e-viewer';")
  })

  test('sees the data but none of the mutation controls', async ({ page }) => {
    await login(page, 'e2e-viewer', 'Viewer-pass-123')

    // read-only navigation: no admin-only pages in the menu
    const nav = page.getByRole('navigation')
    await expect(nav.getByRole('link', { name: 'Diff Timeline' })).toBeVisible()
    for (const hidden of ['Audit log', 'Dumps']) {
      await expect(nav.getByRole('link', { name: hidden })).toHaveCount(0)
    }

    await nav.getByRole('link', { name: 'Databases' }).click()
    await expect(page.getByRole('cell', { name: DB_NAME })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Add database' })).toHaveCount(0)

    await nav.getByRole('link', { name: 'Diff Timeline' }).click()
    await selectDatabase(page, DB_NAME)
    await expect(events(page, 'UPDATE').first()).toBeVisible() // can read history
    await expect(page.getByRole('button', { name: 'Snapshot now' })).toHaveCount(0)

    // Schema Manager shows the list, without buttons the server would refuse
    await nav.getByRole('link', { name: 'Schema Manager' }).click()
    await expect(page.getByRole('heading', { name: 'Schema Manager' })).toBeVisible()
    await selectDatabase(page, DB_NAME)
    await expect(page.getByRole('cell', { name: 'accounts' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Scan', exact: true })).toHaveCount(0)

    // and the server agrees, not just the UI
    const denied = await page.request.post('/api/databases', { data: { name: 'x', engine_type: 'sqlite', connection_string: '/tmp/x.db' } })
    expect(denied.status()).toBe(403)
    const dumps = await page.request.get('/api/dump-jobs')
    expect(dumps.status()).toBe(403)
  })
})
