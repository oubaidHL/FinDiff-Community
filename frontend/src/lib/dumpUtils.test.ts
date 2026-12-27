// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { appendLog, formatBytes, formatDuration, isActive, presetKey, progressPercent, shareState } from './dumpUtils'

describe('progressPercent', () => {
  it('is null until the table count is known, and 100 when done', () => {
    expect(progressPercent({ status: 'running', tables_done: 0, tables_total: 0 })).toBeNull()
    expect(progressPercent({ status: 'running', tables_done: 3, tables_total: 12 })).toBe(25)
    expect(progressPercent({ status: 'running', tables_done: 12, tables_total: 12 })).toBe(100)
    expect(progressPercent({ status: 'succeeded', tables_done: 0, tables_total: 0 })).toBe(100)
    expect(progressPercent({ status: 'running', tables_done: 99, tables_total: 12 })).toBe(100) // never above 100
  })
})

describe('formatBytes', () => {
  it('scales units', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(5 * 1024 * 1024)).toBe('5.0 MB')
    expect(formatBytes(300 * 1024 ** 3)).toBe('300 GB')
    expect(formatBytes(-5)).toBe('0 B')
  })
})

describe('formatDuration', () => {
  const t0 = '2026-01-01T00:00:00Z'
  it('formats finished and running jobs', () => {
    expect(formatDuration(t0, '2026-01-01T00:00:42Z')).toBe('42s')
    expect(formatDuration(t0, '2026-01-01T00:03:05Z')).toBe('3m 5s')
    expect(formatDuration(t0, '2026-01-01T02:10:00Z')).toBe('2h 10m')
    expect(formatDuration(t0, null, Date.parse('2026-01-01T00:00:10Z'))).toBe('10s')
    expect(formatDuration(null, null)).toBe('—')
    expect(formatDuration('garbage', null)).toBe('—')
  })
})

describe('schedule presets and status helpers', () => {
  it('maps minutes to a preset', () => {
    expect(presetKey(1440)).toBe('daily')
    expect(presetKey(90)).toBeNull()
  })
  it('knows which statuses are in flight', () => {
    expect(isActive('queued')).toBe(true)
    expect(isActive('running')).toBe(true)
    expect(isActive('failed')).toBe(false)
  })
})

describe('shareState', () => {
  const base = { revoked_at: null, expires_at: '2026-06-01T00:00:00Z', downloads: 0, max_downloads: 2 }
  const now = Date.parse('2026-05-01T00:00:00Z')
  it('prioritises revoked, then expired, then exhausted', () => {
    expect(shareState(base, now)).toBe('active')
    expect(shareState({ ...base, downloads: 2 }, now)).toBe('exhausted')
    expect(shareState({ ...base, expires_at: '2026-04-01T00:00:00Z', downloads: 2 }, now)).toBe('expired')
    expect(shareState({ ...base, revoked_at: '2026-04-30T00:00:00Z', expires_at: '2026-04-01T00:00:00Z' }, now)).toBe('revoked')
  })
})

describe('appendLog', () => {
  it('keeps order, drops repeats and stale lines', () => {
    let logs: { seq: number }[] = []
    logs = appendLog(logs, { seq: 1 })
    logs = appendLog(logs, { seq: 2 })
    expect(appendLog(logs, { seq: 2 })).toBe(logs) // same array: nothing re-rendered
    expect(appendLog(logs, { seq: 1 })).toBe(logs)
    expect(appendLog(logs, { seq: 3 }).map((l) => l.seq)).toEqual([1, 2, 3])
  })
  it('bounds memory', () => {
    let logs: { seq: number }[] = []
    for (let i = 1; i <= 50; i++) logs = appendLog(logs, { seq: i }, 10)
    expect(logs).toHaveLength(10)
    expect(logs[0].seq).toBe(41)
    expect(logs[9].seq).toBe(50)
  })
})
