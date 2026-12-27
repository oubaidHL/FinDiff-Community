// SPDX-License-Identifier: AGPL-3.0-only

import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import '@/i18n'
import type { TableMapping } from '@/api/mappings'
import ScanSettings from './ScanSettings'

const table = {
  SchemaName: 'public',
  TableName: 'rates',
  Columns: [
    { SchemaName: 'public', TableName: 'rates', ColumnName: 'id', DataType: 'integer' },
    { SchemaName: 'public', TableName: 'rates', ColumnName: 'updated_at', DataType: 'timestamp' },
  ],
}
const mapping = { id: 'm1', scan_strategy: 'full', full_reconcile_every_n_runs: 24, large_table_ack: true } as TableMapping

describe('ScanSettings', () => {
  const fetchMock = vi.fn()
  beforeEach(() => {
    fetchMock.mockReset().mockResolvedValue({ ok: true, status: 200, json: async () => ({ status: 'ok' }) })
    vi.stubGlobal('fetch', fetchMock)
  })
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('offers only the strategies that fit the engine', () => {
    const { container } = render(<ScanSettings engine="postgres" table={table} mapping={mapping} onSaved={() => {}} />)
    const values = [...container.querySelectorAll('select')[0].options].map((o) => o.value)
    expect(values).toEqual(['full', 'watermark', 'pg_logical'])
  })

  it('needs a column for the watermark strategy and saves every setting', async () => {
    const onSaved = vi.fn()
    const { container } = render(<ScanSettings engine="sqlite" table={table} mapping={mapping} onSaved={onSaved} />)
    const [strategy, interval] = container.querySelectorAll('select')
    fireEvent.change(strategy, { target: { value: 'watermark' } })
    fireEvent.change(interval, { target: { value: '3600' } })
    const button = screen.getByRole('button') as HTMLButtonElement
    expect(button.disabled).toBe(true)
    fireEvent.change(container.querySelectorAll('select')[2], { target: { value: 'updated_at' } })
    fireEvent.click(button)
    await waitFor(() => expect(onSaved).toHaveBeenCalled())
    expect(fetchMock.mock.calls[0][0]).toBe('/api/table-mappings/m1/scan-settings')
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({
      scan_strategy: 'watermark',
      watermark_column: 'updated_at',
      full_reconcile_every_n_runs: 24,
      snapshot_interval_seconds: 3600,
      large_table_ack: true,
    })
  })
})
