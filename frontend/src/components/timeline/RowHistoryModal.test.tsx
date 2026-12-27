// SPDX-License-Identifier: AGPL-3.0-only

import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import '@/i18n'
import type { DiffEvent } from '@/api/diffEvents'
import RowHistoryModal from './RowHistoryModal'

const event = { ID: 'e1', DatabaseID: 'd1', TableName: 'public.rates', RowPrimaryKey: 'id=1&x', ChangeType: 'UPDATE', OldValuesJSON: '{"rt":"1","ok":"a"}', NewValuesJSON: '{"rt":"2","ok":"a"}', DetectedAt: '2026-03-01T10:00:00Z' } as DiffEvent

describe('RowHistoryModal', () => {
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('asks for exactly this row and shows business labels', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ events: [event], total: 1 }) })
    vi.stubGlobal('fetch', fetchMock)
    render(<RowHistoryModal event={event} labels={{ table: 'Interest rates', columns: { rt: 'Rate' } }} onClose={() => {}} />)
    expect(await screen.findByText('Rate')).toBeTruthy()
    expect(screen.getByText(/Interest rates/)).toBeTruthy()
    const url = new URL(fetchMock.mock.calls[0][0], 'http://x')
    expect(url.searchParams.get('table_name')).toBe('public.rates')
    expect(url.searchParams.get('row_key')).toBe('id=1&x')
  })
})
