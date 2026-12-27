// SPDX-License-Identifier: AGPL-3.0-only

import type { DumpJob, DumpShare, DumpStatus } from '@/api/dumps'

export function isActive(status: DumpStatus): boolean {
  return status === 'queued' || status === 'running'
}

// Progress by completed tables. Row totals are unknown until a table finishes,
// so a row-based percentage would jump around; null means "not measurable yet".
export function progressPercent(job: Pick<DumpJob, 'status' | 'tables_done' | 'tables_total'>): number | null {
  if (job.status === 'succeeded') return 100
  if (job.tables_total <= 0) return null
  return Math.min(100, Math.round((job.tables_done / job.tables_total) * 100))
}

export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${i === 0 ? v : v.toFixed(v >= 100 ? 0 : 1)} ${units[i]}`
}

export function formatDuration(startIso: string | null, endIso: string | null, nowMs: number = Date.now()): string {
  if (!startIso) return '—'
  const start = Date.parse(startIso)
  const end = endIso ? Date.parse(endIso) : nowMs
  if (Number.isNaN(start) || Number.isNaN(end)) return '—'
  const s = Math.max(0, Math.round((end - start) / 1000))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ${s % 60}s`
  return `${Math.floor(m / 60)}h ${m % 60}m`
}

export const SCHEDULE_PRESETS = [
  { minutes: 60, key: 'hourly' },
  { minutes: 360, key: 'every6h' },
  { minutes: 1440, key: 'daily' },
  { minutes: 10080, key: 'weekly' },
] as const

export function presetKey(minutes: number): string | null {
  return SCHEDULE_PRESETS.find((p) => p.minutes === minutes)?.key ?? null
}

export type ShareState = 'active' | 'expired' | 'revoked' | 'exhausted'

export function shareState(s: Pick<DumpShare, 'revoked_at' | 'expires_at' | 'downloads' | 'max_downloads'>, nowMs: number = Date.now()): ShareState {
  if (s.revoked_at) return 'revoked'
  if (Date.parse(s.expires_at) <= nowMs) return 'expired'
  if (s.downloads >= s.max_downloads) return 'exhausted'
  return 'active'
}

// Merge a log line into an ordered list: ignores repeats and anything older than the
// last line (an SSE reconnect replays from the last seen id, but be defensive), and
// bounds memory for very chatty jobs.
export function appendLog<T extends { seq: number }>(logs: T[], line: T, max = 5000): T[] {
  const last = logs[logs.length - 1]
  if (last && line.seq <= last.seq) return logs
  const next = logs.length >= max ? logs.slice(logs.length - max + 1) : logs.slice()
  next.push(line)
  return next
}
