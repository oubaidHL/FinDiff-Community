// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import type { TableScanFootprint } from '@/api/databases'
import { canBeWatermark, BIG_ROWS_PER_RUN, SLOW_AVG_MS, isFullScan, rowsPerRun, shouldSuggestIncremental, sortByCost, totalCostMs } from './scanAdvice'

function fp(over: Partial<TableScanFootprint>): TableScanFootprint {
  return {
    table_name: 'T',
    strategy: 'full',
    run_count: 1,
    avg_duration_ms: 100,
    last_duration_ms: 100,
    total_rows_scanned: 100,
    last_run_at: '2026-10-17T10:00:00Z',
    ...over,
  }
}

describe('isFullScan', () => {
  it('treats the three incremental strategies as not full', () => {
    for (const s of ['watermark', 'oracle_scn', 'mssql_change_tracking', 'pg_logical', 'mysql_binlog']) expect(isFullScan(s)).toBe(false)
  })
  it('treats full, empty and unknown strategies as full scans', () => {
    for (const s of ['full', '', 'something_new']) expect(isFullScan(s)).toBe(true)
  })
})

describe('rowsPerRun', () => {
  it('averages rows over runs', () => expect(rowsPerRun(fp({ run_count: 4, total_rows_scanned: 1000 }))).toBe(250))
  it('is 0 (not NaN/Infinity) when there are no runs', () => expect(rowsPerRun(fp({ run_count: 0, total_rows_scanned: 0 }))).toBe(0))
})

describe('shouldSuggestIncremental', () => {
  it('fires for a slow full scan', () => expect(shouldSuggestIncremental(fp({ avg_duration_ms: SLOW_AVG_MS }))).toBe(true))
  it('fires for a big full scan even when fast', () =>
    expect(shouldSuggestIncremental(fp({ run_count: 1, total_rows_scanned: BIG_ROWS_PER_RUN }))).toBe(true))
  it('stays quiet just below both thresholds', () =>
    expect(shouldSuggestIncremental(fp({ avg_duration_ms: SLOW_AVG_MS - 1, run_count: 1, total_rows_scanned: BIG_ROWS_PER_RUN - 1 }))).toBe(false))
  it('never fires for an incremental strategy, however expensive', () =>
    expect(shouldSuggestIncremental(fp({ strategy: 'watermark', avg_duration_ms: 60_000, total_rows_scanned: 9_999_999 }))).toBe(false))
})

describe('sortByCost', () => {
  it('orders by avg duration x runs, descending, without mutating the input', () => {
    const cheapFrequent = fp({ table_name: 'frequent', avg_duration_ms: 100, run_count: 500 }) // 50,000
    const slowRare = fp({ table_name: 'rare', avg_duration_ms: 9000, run_count: 2 }) // 18,000
    const tiny = fp({ table_name: 'tiny', avg_duration_ms: 5, run_count: 3 }) // 15
    const input = [tiny, slowRare, cheapFrequent]
    expect(sortByCost(input).map((f) => f.table_name)).toEqual(['frequent', 'rare', 'tiny'])
    expect(input.map((f) => f.table_name)).toEqual(['tiny', 'rare', 'frequent'])
    expect(totalCostMs(cheapFrequent)).toBe(50_000)
  })
})

describe('canBeWatermark', () => {
  it('offers dates and numbers, not text or yes/no columns', () => {
    for (const t of ['timestamp with time zone', 'datetime2', 'DATE', 'integer', 'bigint', 'NUMBER', 'numeric(10,2)', 'TIMESTAMP(6)', 'rowversion', 'INT UNSIGNED']) expect(canBeWatermark(t), t).toBe(true)
    for (const t of ['boolean', 'bit', 'varchar(20)', 'VARCHAR2', 'text', 'jsonb', 'uuid', 'uniqueidentifier', 'CLOB', 'bytea', 'varbinary', 'integer[]']) expect(canBeWatermark(t), t).toBe(false)
  })
})
