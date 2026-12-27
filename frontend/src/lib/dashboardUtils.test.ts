// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { combineDaily, healthOf, timeAgo, trendPercent } from './dashboardUtils'
import type { DashAttention, DashDatabase } from '@/api/dashboard'

const db = (over: Partial<DashDatabase>): DashDatabase => ({
  id: 'a', name: 'a', engine_type: 'postgres', is_active: true, interval_seconds: 900, last_scan_at: '2026-10-18T11:00:00Z', scan_errors_24h: 0,
  changes_24h: 0, changes_prev_24h: 0, schema_changes_7d: 0, anomalies_7d: 0,
  daily: [{ date: '2026-10-17', insert: 1, update: 2, delete: 0 }, { date: '2026-10-18', insert: 0, update: 1, delete: 3 }], ...over,
})
const att = (a: Partial<DashAttention>): DashAttention => ({ kind: 'stale', severity: 'warning', count: 0, href: '/', ...a })

describe('healthOf', () => {
  it('is paused whatever else is wrong', () => {
    expect(healthOf(db({ is_active: false }), [att({ database_id: 'a', severity: 'error' })])).toBe('paused')
  })
  it('does not call a database healthy before its first scan', () => {
    expect(healthOf(db({ last_scan_at: null }), [])).toBe('waiting')
    expect(healthOf(db({ last_scan_at: null }), [att({ database_id: 'a' })])).toBe('warning')
  })
  it('takes the worst severity flagged against that database only', () => {
    expect(healthOf(db({}), [])).toBe('healthy')
    expect(healthOf(db({}), [att({ database_id: 'b', severity: 'error' })])).toBe('healthy')
    expect(healthOf(db({}), [att({ database_id: 'a', severity: 'info' })])).toBe('healthy')
    expect(healthOf(db({}), [att({ database_id: 'a' }), att({ database_id: 'a', severity: 'error' })])).toBe('error')
    expect(healthOf(db({}), [att({ database_id: 'a' })])).toBe('warning')
  })
})

describe('combineDaily', () => {
  it('sums every database, or picks one', () => {
    const b = db({ id: 'b', daily: [{ date: '2026-10-17', insert: 10, update: 0, delete: 0 }, { date: '2026-10-18', insert: 0, update: 0, delete: 1 }] })
    const all = combineDaily([db({}), b], 'all')
    expect(all[0]).toEqual({ date: '2026-10-17', insert: 11, update: 2, delete: 0 })
    expect(all[1].delete).toBe(4)
    expect(combineDaily([db({}), b], 'b')[0].insert).toBe(10)
    expect(combineDaily([], 'all')).toEqual([])
  })
})

describe('trendPercent', () => {
  it('compares with the previous period', () => {
    expect(trendPercent(12, 10)).toBe(20)
    expect(trendPercent(5, 10)).toBe(-50)
    expect(trendPercent(0, 0)).toBe(0)
    expect(trendPercent(4, 0)).toBeNull()
  })
})

describe('timeAgo', () => {
  const now = Date.parse('2026-10-18T12:00:00Z')
  it('speaks in the largest sensible unit', () => {
    expect(timeAgo('2026-10-18T11:55:00Z', now, 'en')).toBe('5 minutes ago')
    expect(timeAgo('2026-10-18T09:00:00Z', now, 'en')).toBe('3 hours ago')
    expect(timeAgo('2026-10-16T12:00:00Z', now, 'en')).toBe('2 days ago')
    expect(timeAgo(null, now, 'en')).toBe('')
  })
})
