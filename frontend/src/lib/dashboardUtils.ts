// SPDX-License-Identifier: AGPL-3.0-only

import type { DashAttention, DashDatabase, DashDay } from '@/api/dashboard'

export type HealthState = 'paused' | 'error' | 'warning' | 'waiting' | 'healthy'

// A database's state is the worst thing flagged against it; paused ones are never "unhealthy".
export function healthOf(db: DashDatabase, attention: DashAttention[]): HealthState {
  if (!db.is_active) return 'paused'
  const mine = attention.filter((a) => a.database_id === db.id)
  if (mine.some((a) => a.severity === 'error')) return 'error'
  if (mine.some((a) => a.severity === 'warning')) return 'warning'
  if (!db.last_scan_at) return 'waiting' // never scanned: nobody knows yet whether it is healthy
  return 'healthy'
}

export const dayTotal = (d: DashDay) => d.insert + d.update + d.delete

// Sums the daily series of the chosen database, or of all of them.
export function combineDaily(dbs: DashDatabase[], databaseId: string): DashDay[] {
  const pick = databaseId === 'all' ? dbs : dbs.filter((d) => d.id === databaseId)
  if (pick.length === 0) return []
  return pick[0].daily.map((day, i) => ({
    date: day.date,
    insert: pick.reduce((s, d) => s + (d.daily[i]?.insert ?? 0), 0),
    update: pick.reduce((s, d) => s + (d.daily[i]?.update ?? 0), 0),
    delete: pick.reduce((s, d) => s + (d.daily[i]?.delete ?? 0), 0),
  }))
}

// Percent change between two counts; null when there is nothing to compare against.
export function trendPercent(now: number, before: number): number | null {
  if (before === 0) return now === 0 ? 0 : null
  return Math.round(((now - before) / before) * 100)
}

export function timeAgo(iso: string | null | undefined, now: number, lang: string): string {
  if (!iso) return ''
  const secs = Math.round((new Date(iso).getTime() - now) / 1000)
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: 'auto' })
  const abs = Math.abs(secs)
  if (abs < 60) return rtf.format(secs, 'second')
  if (abs < 3600) return rtf.format(Math.round(secs / 60), 'minute')
  if (abs < 86400) return rtf.format(Math.round(secs / 3600), 'hour')
  return rtf.format(Math.round(secs / 86400), 'day')
}
