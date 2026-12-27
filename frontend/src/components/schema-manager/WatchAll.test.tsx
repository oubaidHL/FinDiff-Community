// SPDX-License-Identifier: AGPL-3.0-only

import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import '@/i18n'
import type { TableMapping } from '@/api/mappings'
import WatchAll from './WatchAll'

describe('WatchAll', () => {
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('watches only the tables that are not watched yet and keeps their labels', async () => {
    const mappings = new Map([
      ['a', { raw_table_name: 'a', is_monitored: true } as TableMapping],
      ['b', { raw_table_name: 'b', is_monitored: false, business_label: 'Rates', group_id: 'g1' } as TableMapping],
    ])
    const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => ({ ok: true, status: 200, json: async () => (init?.method === 'PUT' ? { id: 'x' } : [...mappings.values()]) }))
    vi.stubGlobal('fetch', fetchMock)
    const onDone = vi.fn()
    render(<WatchAll databaseId="d" tables={['a', 'b', 'c']} mappings={mappings} onDone={onDone} />)
    fireEvent.click(screen.getByRole('button'))
    expect(fetchMock).not.toHaveBeenCalled()
    fireEvent.click(screen.getAllByRole('button').at(-1)!)
    await waitFor(() => expect(onDone).toHaveBeenCalled())
    const saved = fetchMock.mock.calls.filter((c) => c[1]?.method === 'PUT')
    expect(saved.map((c) => c[0])).toEqual(['/api/databases/d/table-mappings/b', '/api/databases/d/table-mappings/c'])
    expect(JSON.parse(String(saved[0][1]?.body))).toMatchObject({ is_monitored: true, business_label: 'Rates', group_id: 'g1' })
  })
})
