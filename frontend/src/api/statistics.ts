// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface StatsObject {
  table: string
  kind: 'table' | 'partition' | 'subpartition' | 'index' | 'columns'
  name?: string
  last_analyzed: string | null
  num_rows: number | null
  changes: number | null
  stale_after: number | null
  stale: boolean
  missing: boolean
  locked?: string
  auto_off: boolean
  incremental: boolean
}

export interface PartCount {
  total: number
  stale: number
  missing: number
  locked: number
}

export interface StatsTable extends StatsObject {
  watched: boolean
  parts: PartCount
  indexes: PartCount
}

export type RunStatus = 'completed' | 'running' | 'failed' | 'timed_out' | 'stopped' | 'other'

export interface StatsRun {
  id: string
  source: 'gather' | 'task' | 'auto' | 'scheduler'
  name: string
  target?: string
  job?: string
  status: RunStatus
  raw_status: string
  start: string
  end: string | null
  seconds: number
  error?: string
}

export interface StatsGap {
  part: string
  views?: string[]
  grants?: string[]
  partial: boolean
  error?: string
}

export interface StatsFinding {
  key: string
  kind: string
  subject: string
  table: string
  seen: string
  expected: string
  first_seen_at: string
  alert_after: string
  alerted_at: string | null
}

export interface StatsSilence {
  id: string
  kind: string
  subject: string
  key: string // of one single problem
  until: string
  created_by: string
}

export interface StatsSettings {
  enabled: boolean
  interval_minutes: number
  large_rows: number
  max_age_days: number
  grace_hours: number
  stale: boolean
  missing: boolean
  locked: boolean
  failed: boolean
  slow: boolean
  no_run_hours: number
  jobs: string[]
}

export interface StatsView {
  engine: string
  settings: StatsSettings
  checked_at: string | null
  read_at: string | null
  last_error: string
  findings: StatsFinding[]
  silences: StatsSilence[]
  report: {
    tables: StatsTable[]
    runs: StatsRun[]
    gaps: StatsGap[]
    settings: { name: string; value: string; problem: boolean }[]
    runs_known: boolean
  } | null
}

export const statisticsApi = {
  get: (databaseId: string) => api.get<StatsView>(`/databases/${databaseId}/statistics`),
  parts: (databaseId: string, table: string) => api.get<StatsObject[]>(`/databases/${databaseId}/statistics/parts?table=${encodeURIComponent(table)}`),
  check: (databaseId: string) => api.post<StatsView>(`/databases/${databaseId}/statistics/check`),
  saveSettings: (databaseId: string, settings: StatsSettings) => api.put<void>(`/databases/${databaseId}/statistics/settings`, settings),
  snooze: (databaseId: string, finding: StatsFinding, hours: number) => api.post<{ id: string }>(`/databases/${databaseId}/statistics/silences`, { kind: finding.kind, subject: finding.subject, key: finding.subject ? '' : finding.key, hours }),
  wake: (id: string) => api.delete<void>(`/statistics-silences/${id}`),
}
