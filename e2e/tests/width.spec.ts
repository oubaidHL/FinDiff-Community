// SPDX-License-Identifier: AGPL-3.0-only

import { join } from 'node:path'
import { expect, test, type Page } from '@playwright/test'
import { context, login, sqlite } from './helpers'

// On a phone no page is wider than the screen, and the menu gives way to the page.
const ctx = context()
const store = join(ctx.dataDir, 'findiff.db')
const WIDTH = 375
test.use({ viewport: { width: WIDTH, height: 740 } })

async function signIn(page: Page, username: string, password: string) {
  await login(page, username, password).catch(() => {}) // the links of the menu are hidden on a phone
  await expect(page.getByRole('button', { name: 'Open menu' })).toBeVisible()
}

const width = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth)

async function fits(page: Page, what: string) {
  await page.waitForLoadState('networkidle')
  expect(await width(page), what).toBeLessThanOrEqual(WIDTH)
}

test.beforeAll(async ({ request }) => {
  expect((await request.post('/api/auth/login', { data: ctx.admin })).ok()).toBeTruthy()
  const made = await request.post('/api/users', { data: { username: 'e2e-phone', temp_password: 'Editor-pass-123', role: 'editor' } })
  expect([200, 201, 409]).toContain(made.status())
  sqlite(store, `pragma busy_timeout = 5000; update users set must_change_password = 0 where username = 'e2e-phone';
    insert or replace into app_events (id, event_type, source_module, severity, message, created_at)
    values ('e2e-long', 'SNAPSHOT_FAILED', 'diffengine', 'ERROR', '${'a long message without an end '.repeat(12)}', '2099-01-01 00:00:00 +0000 UTC');`)
})

test('every page fits a phone', async ({ page }) => {
  await signIn(page, ctx.admin.username, ctx.admin.password)
  const paths = ['/', '/databases', '/schema-manager', '/diff-timeline', '/drift-view', '/system-health', '/audit-log', '/data-integrity', '/statistics', '/dumps', '/about', '/settings']
  for (const language of ['fr', 'en']) {
    await page.evaluate((l) => localStorage.setItem('findiff_language', l), language)
    for (const path of paths) {
      await page.goto(path)
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
      await fits(page, `${path} in ${language}`)
    }
  }
  for (const kind of ['Slack', 'Teams', 'Email', 'Webhook', 'PagerDuty', 'Opsgenie']) {
    await page.getByRole('button', { name: kind, exact: true }).click()
    await expect(page.getByLabel('Channel name').last()).toHaveValue(/./)
    await fits(page, `settings with an alert channel: ${kind}`)
  }
})

test('a long message does not widen the dashboard of an editor', async ({ page }) => {
  await signIn(page, 'e2e-phone', 'Editor-pass-123')
  await expect(page.getByText('a long message without an end').first()).toBeVisible()
  await fits(page, 'dashboard')
})

test('the menu closes, also on the page that is already open', async ({ page }) => {
  await signIn(page, ctx.admin.username, ctx.admin.password)
  for (const entry of ['Dashboard', 'Databases', 'Databases']) {
    await page.getByRole('button', { name: 'Open menu' }).click()
    await page.getByRole('link', { name: entry, exact: true }).click()
    await expect(page.locator('#app-sidebar')).toHaveAttribute('inert')
  }
})
