// SPDX-License-Identifier: AGPL-3.0-only

import { defineConfig } from '@playwright/test'

// One real FinDiff process (Go binary with the built UI embedded) on a throwaway
// data directory, plus a seeded SQLite file to monitor. No external database needed.
//
// Locally the installed Google Chrome is used (no browser download); in CI,
// Chromium is installed with `npm run install:browser`. Set E2E_CHANNEL= to force
// the bundled Chromium locally too.
const channel = process.env.E2E_CHANNEL !== undefined ? process.env.E2E_CHANNEL || undefined : process.env.CI ? undefined : 'chrome'

export default defineConfig({
  testDir: './tests',
  fullyParallel: false, // the tests share one server and one seeded database, in order
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  timeout: 60_000,
  expect: { timeout: 10_000 },
  reporter: process.env.CI ? [['github'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: 'http://127.0.0.1:18080',
    locale: 'en-US',
    channel,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  webServer: {
    command: 'node scripts/serve.mjs',
    url: 'http://127.0.0.1:18080/api/livez',
    timeout: 240_000, // includes building the Go binary
    reuseExistingServer: false,
    stdout: 'pipe',
    stderr: 'pipe',
  },
})
