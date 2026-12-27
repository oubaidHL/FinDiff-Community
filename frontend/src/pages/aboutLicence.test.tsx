// SPDX-License-Identifier: AGPL-3.0-only

import { cleanup, screen, waitFor } from '@testing-library/react'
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
  fakeApi({ 'GET /auth/me': admin, 'GET /version': { enabled: true, current, latest: current, update_available: false, checked_at: null } })
  renderPage(<AboutPage />)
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
})
