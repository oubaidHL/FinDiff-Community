// SPDX-License-Identifier: AGPL-3.0-only

import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import '@/i18n'
import UntickedColumnsNotice from './UntickedColumnsNotice'

describe('UntickedColumnsNotice', () => {
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('lists the columns by table and goes away for good once it is read', async () => {
    const fetchMock = vi.fn().mockImplementation(async (_url: string, init?: RequestInit) => ({
      ok: true,
      status: 200,
      json: async () => (init?.method === 'DELETE' ? { status: 'ok' } : [{ database: 'prod', table: 'rates', column: 'touched_by' }, { database: 'prod', table: 'rates', column: 'note' }]),
    }))
    vi.stubGlobal('fetch', fetchMock)
    render(<MemoryRouter><UntickedColumnsNotice /></MemoryRouter>)
    expect((await screen.findByRole('listitem')).textContent).toBe('prod · rates: touched_by, note')
    fireEvent.click(screen.getByRole('button'))
    await waitFor(() => expect(screen.queryByRole('listitem')).toBeNull())
    expect(fetchMock.mock.calls.some(([url, init]) => String(url).endsWith('/notices/unticked-columns') && init?.method === 'DELETE')).toBe(true)
  })
})
