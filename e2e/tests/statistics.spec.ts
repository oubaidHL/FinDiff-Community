// SPDX-License-Identifier: AGPL-3.0-only

import { createServer, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { join } from 'node:path'
import { expect, test, type Page } from '@playwright/test'
import { context, login, selectDatabase, sqlite } from './helpers'

// The Statistics page: read, settings, a problem and its alert, snooze, and what each role may do.
const ctx = context()
const NAME = 'e2e-statistics'
const source = join(ctx.dataDir, '..', 'statistics.db')
const store = join(ctx.dataDir, 'findiff.db')
let hook: Server
const alerts: { event: string; change_type: string; table_raw: string }[] = []

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ request }) => {
  hook = createServer((req, res) => {
    let body = ''
    req.on('data', (c) => (body += c))
    req.on('end', () => {
      alerts.push(JSON.parse(body))
      res.end()
    })
  })
  await new Promise<void>((done) => hook.listen(0, '127.0.0.1', done))

  sqlite(source, `drop table if exists rates; drop table if exists notes; drop table if exists sqlite_stat1;
    create table rates(id integer primary key, code text, rate real); create index rates_code on rates(code); insert into rates values (1, 'A', 1.5), (2, 'B', 2.5);
    create table notes(id integer primary key, what text); insert into notes values (1, 'x');`)
  expect((await request.post('/api/auth/login', { data: ctx.admin })).ok()).toBeTruthy()
  const made = await request.post('/api/databases', { data: { name: NAME, engine_type: 'sqlite', connection_string: source, snapshot_interval_seconds: 86400 } })
  expect(made.ok()).toBeTruthy()
  const { id } = await made.json()
  expect((await request.put(`/api/databases/${id}/table-mappings/rates`, { data: { is_monitored: true } })).ok()).toBeTruthy()
  const url = `http://127.0.0.1:${(hook.address() as AddressInfo).port}/`
  const channel = { name: 'e2e-statistics', type: 'generic_http', webhook_url: url, enabled: true }
  expect((await request.put('/api/settings/webhooks', { data: [channel] })).ok()).toBeTruthy()
  const viewer = await request.post('/api/users', { data: { username: 'e2e-stats-viewer', temp_password: 'Viewer-pass-123', role: 'viewer' } })
  expect([200, 201, 409]).toContain(viewer.status())
  sqlite(store, `pragma busy_timeout = 5000; update users set must_change_password = 0 where username = 'e2e-stats-viewer';`)
})

test.afterAll(async ({ request }) => {
  await request.post('/api/auth/login', { data: ctx.admin })
  await request.put('/api/settings/webhooks', { data: [] })
  hook.close()
})

async function open(page: Page, username = ctx.admin.username, password = ctx.admin.password) {
  await login(page, username, password)
  await page.getByRole('link', { name: 'Statistics', exact: true }).click()
  await selectDatabase(page, NAME)
}

const check = (page: Page) => page.getByRole('button', { name: 'Check now' }).click()

test('reads the statistics and lists the tables', async ({ page }) => {
  await open(page)
  await expect(page.getByText('Not checked yet')).toBeVisible()
  await check(page)
  const rates = page.getByRole('row', { name: /rates/ })
  await expect(rates.getByText('Missing')).toBeVisible()
  await expect(rates.getByText('Watched')).toBeVisible()
  await expect(page.getByText('No problem found.')).toBeVisible() // off by default for SQLite
  await expect(page.getByText('SQLite keeps no list of past runs.', { exact: false })).toBeVisible()
  await page.getByLabel('Show', { exact: true }).selectOption('missing')
  await expect(page.getByRole('row', { name: /notes/ })).toHaveCount(0)
  await expect(rates).toBeVisible()
})

test('a rule finds the problem, sends one alert, and the problem can be snoozed', async ({ page }) => {
  await open(page)
  await page.getByRole('button', { name: 'Settings', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Missing statistics').check()
  await dialog.getByLabel('Stale or missing: wait before the alert (hours)').fill('0')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()
  await check(page)
  const problem = page.getByRole('listitem').filter({ hasText: 'Missing statistics' })
  await expect(problem).toContainText('The table has rows but no statistics.')
  await expect(problem).toContainText('Alert raised')
  await expect.poll(() => alerts.length).toBe(1)
  expect(alerts[0]).toMatchObject({ event: 'FINDIFF_STATISTICS', change_type: 'STATS_MISSING', table_raw: 'rates' })

  await problem.getByRole('combobox').selectOption('7')
  await expect(problem.first()).toContainText('Snoozed until')
  await page.getByRole('button', { name: 'End snooze' }).click()
  await expect(page.getByRole('button', { name: 'End snooze' })).toHaveCount(0)

  sqlite(source, 'analyze;')
  await check(page)
  await expect(page.getByText('No problem found.')).toBeVisible()
  expect(alerts).toHaveLength(1)
})

test('a viewer reads, and changes nothing', async ({ page }) => {
  await open(page, 'e2e-stats-viewer', 'Viewer-pass-123')
  await expect(page.getByRole('row', { name: /rates/ })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Check now' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Settings', exact: true })).toHaveCount(0)
})

test('the page is there in French', async ({ page }) => {
  await open(page)
  await page.evaluate(() => localStorage.setItem('findiff_language', 'fr'))
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Statistiques' })).toBeVisible()
  await expect(page.getByRole('heading', { level: 2, name: 'Collectes' })).toBeVisible()
})
