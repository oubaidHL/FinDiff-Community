// SPDX-License-Identifier: AGPL-3.0-only

import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, type Page } from '@playwright/test'

const here = dirname(fileURLToPath(import.meta.url))

export interface RunContext {
  baseURL: string
  source: string // the SQLite file FinDiff monitors
  dataDir: string // FinDiff's own data directory
  admin: { username: string; password: string }
}

export function context(): RunContext {
  return JSON.parse(readFileSync(join(here, '..', '.run', 'context.json'), 'utf8'))
}

// Runs SQL against a SQLite file with the sqlite3 CLI (the source database
// changes behind FinDiff's back, exactly as production data would).
export function sqlite(file: string, sql: string): string {
  return execFileSync('sqlite3', [file, sql], { encoding: 'utf8' }).trim()
}

// The first-run tour is stored per account in localStorage. Most tests are not
// about the tour, so it is marked as seen before the app loads; the first test
// exercises the real thing.
export async function skipTourFor(page: Page, username: string) {
  await page.addInitScript((key) => localStorage.setItem(key, 'true'), `findiff_onboarding_complete_${username}`)
}

export async function login(page: Page, username: string, password: string, opts: { tour?: boolean } = {}) {
  if (!opts.tour) await skipTourFor(page, username)
  await page.goto('/login')
  await page.getByLabel('Username').fill(username)
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('link', { name: 'Dashboard' })).toBeVisible()
}

export async function selectDatabase(page: Page, name: string) {
  await page.getByLabel('Database', { exact: true }).selectOption({ label: name })
}

// Diff events on the timeline are list items; optionally only one change type.
export function events(page: Page, changeType?: 'INSERT' | 'UPDATE' | 'DELETE') {
  const items = page.getByRole('main').getByRole('listitem')
  return changeType ? items.filter({ hasText: changeType }) : items.filter({ hasText: /^(INSERT|UPDATE|DELETE)/ })
}
