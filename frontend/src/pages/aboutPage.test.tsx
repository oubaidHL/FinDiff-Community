// SPDX-License-Identifier: AGPL-3.0-only

import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import '@/i18n'
import { admin, fakeApi, renderPage } from '@/test/fakeApi'
import AboutPage from './AboutPage'

beforeEach(() => localStorage.clear())
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const open = (current: string) => {
  const build = { go: 'go1.27.0', platform: 'linux/arm64' }
  const api = fakeApi({ 'GET /auth/me': admin, 'GET /version': { enabled: true, current, latest: current, update_available: false, checked_at: null, build } })
  renderPage(<AboutPage />)
  return api
}
const link = (name: string) => screen.getByRole('link', { name }).getAttribute('href')

it('shows the licence, the missing warranty and the source code of the running version', async () => {
  open('1.2.1')
  await waitFor(() => expect(link('Source code')).toBe('https://github.com/NETWORKINI/FinDiff/tree/v1.2.1'))
  expect(link('Licence text')).toBe('https://github.com/NETWORKINI/FinDiff/blob/v1.2.1/LICENSE')
  expect(link('Third-party licences')).toBe('https://github.com/NETWORKINI/FinDiff/blob/v1.2.1/THIRD_PARTY_LICENSES')
  expect(screen.getByText('Copyright (C) 2026 Oubaid Hlaimi')).toBeInTheDocument()
  expect(screen.getByText(/AGPL-3\.0-only/)).toBeInTheDocument()
  expect(screen.getByText(/NO WARRANTY/)).toBeInTheDocument()
})

it('points a development build at the main branch', async () => {
  open('dev')
  await screen.findByText('Development build')
  expect(link('Source code')).toBe('https://github.com/NETWORKINI/FinDiff/tree/main')
  expect(link('Release notes')).toBe('https://github.com/NETWORKINI/FinDiff/releases')
})

it('links to the star button, contributing, bug reports and the notes of the running version, and calls nobody', async () => {
  const api = open('1.2.1')
  await waitFor(() => expect(link('Release notes')).toBe('https://github.com/NETWORKINI/FinDiff/releases/tag/v1.2.1'))
  expect(link('Star on GitHub')).toBe('https://github.com/NETWORKINI/FinDiff')
  expect(link('Contribute')).toBe('https://github.com/NETWORKINI/FinDiff/blob/main/CONTRIBUTING.md')
  expect(link('Report a bug')).toBe('https://github.com/NETWORKINI/FinDiff/discussions/categories/report-a-bug')
  expect(new Set(api.calls.map((c) => `${c.method} ${c.path}`))).toEqual(new Set(['GET /auth/me', 'GET /version']))
})

it('copies what a bug report needs, without the address of the installation', async () => {
  const writeText = vi.fn().mockResolvedValue(undefined)
  vi.stubGlobal('navigator', { userAgent: 'TestBrowser/1.0', clipboard: { writeText } })
  open('1.2.1')
  fireEvent.click(await screen.findByRole('button', { name: 'Copy debug info' }))
  await screen.findByText('Copied. Paste it into your bug report.')
  const text = writeText.mock.calls[0][0] as string
  expect(text).toContain('FinDiff: 1.2.1\nServer: linux/arm64, go1.27.0')
  expect(text).toContain('Browser: TestBrowser/1.0')
  expect(text).not.toContain(window.location.host)
  expect(text).not.toContain('admin')
})
