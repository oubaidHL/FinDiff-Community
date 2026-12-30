// SPDX-License-Identifier: AGPL-3.0-only

import { expect, it } from 'vitest'
import type { StatsFinding, StatsTable } from '@/api/statistics'
import { filterTables, formatDuration, snoozeOf } from './statistics'

const none = { total: 0, stale: 0, missing: 0, locked: 0 }
const table = (name: string, more: Partial<StatsTable> = {}): StatsTable => ({
  table: name, kind: 'table', last_analyzed: null, num_rows: 1, changes: 0, stale_after: null, stale: false, missing: false, auto_off: false, incremental: false, watched: false, parts: none, indexes: none, ...more,
})

it('filters tables, also by the state of their partitions', () => {
  const tables = [table('DWH.SALES', { parts: { ...none, total: 3, stale: 1 } }), table('DWH.RATES', { watched: true }), table('DWH.LOG', { locked: 'ALL' })]
  const names = (f: Parameters<typeof filterTables>[1], q = '') => filterTables(tables, f, q).map((t) => t.table)
  expect(names('all')).toHaveLength(3)
  expect(names('stale')).toEqual(['DWH.SALES'])
  expect(names('problem')).toEqual(['DWH.SALES', 'DWH.LOG'])
  expect(names('watched')).toEqual(['DWH.RATES'])
  expect(names('all', ' rat')).toEqual(['DWH.RATES'])
})

it('writes durations', () => {
  expect([5, 192, 11520].map(formatDuration)).toEqual(['5 s', '3 min 12 s', '3 h 12 min'])
})

it('finds the snooze of a problem', () => {
  const f = { kind: 'STATS_STALE', subject: 'A.T' } as StatsFinding
  const s = (id: string, kind: string, subject: string, until: string) => ({ id, kind, subject, key: '', until, created_by: 'x' })
  expect(snoozeOf(f, [s('1', 'STATS_OLD', 'A.T', '2027'), s('2', '', 'A.X', '2027')])).toBeUndefined()
  expect(snoozeOf(f, [s('1', 'STATS_STALE', 'A.T', '2027-01'), s('2', '', '', '2027-02')])?.id).toBe('2')
  // One for a problem of the whole database hides no table with the same kind of problem.
  const one = { ...s('3', 'STATS_AUTO_OFF', '', '2027'), key: 'STATS_AUTO_OFF|autovacuum' }
  expect(snoozeOf({ kind: 'STATS_AUTO_OFF', subject: 'A.T', key: 'STATS_AUTO_OFF|A.T' } as StatsFinding, [one])).toBeUndefined()
  expect(snoozeOf({ kind: 'STATS_AUTO_OFF', subject: '', key: one.key } as StatsFinding, [one])?.id).toBe('3')
})
