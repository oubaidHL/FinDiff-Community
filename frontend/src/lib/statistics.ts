// SPDX-License-Identifier: AGPL-3.0-only

import type { StatsFinding, StatsRun, StatsSilence, StatsTable } from '@/api/statistics'

export type TableFilter = 'all' | 'problem' | 'watched' | 'stale' | 'missing' | 'locked'
export const TABLE_FILTERS: TableFilter[] = ['all', 'problem', 'watched', 'stale', 'missing', 'locked']

// A table counts as stale, missing or locked when one of its partitions or indexes is.
const has = (t: StatsTable, what: 'stale' | 'missing' | 'locked') => !!t[what] || t.parts[what] > 0 || t.indexes[what] > 0

export function filterTables(tables: StatsTable[], filter: TableFilter, search: string): StatsTable[] {
  const wanted = search.trim().toLowerCase()
  return tables.filter((t) => {
    if (wanted && !t.table.toLowerCase().includes(wanted)) return false
    if (filter === 'all') return true
    if (filter === 'watched') return t.watched
    if (filter === 'problem') return has(t, 'stale') || has(t, 'missing') || has(t, 'locked')
    return has(t, filter)
  })
}

export const isFailedRun = (r: StatsRun) => r.status === 'failed' || r.status === 'timed_out' || r.status === 'stopped'

// 5 -> "5 s", 192 -> "3 min 12 s", 11520 -> "3 h 12 min"
export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds))
  if (s < 60) return `${s} s`
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`
}

// The snooze that covers a finding and lasts longest; an empty kind or subject covers all.
export function snoozeOf(f: StatsFinding, silences: StatsSilence[]): StatsSilence | undefined {
  return silences.filter((s) => (s.key ? s.key === f.key : (!s.kind || s.kind === f.kind) && (!s.subject || s.subject === f.subject))).sort((a, b) => b.until.localeCompare(a.until))[0]
}
