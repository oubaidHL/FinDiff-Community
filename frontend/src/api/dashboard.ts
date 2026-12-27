// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface DashDay {
  date: string
  insert: number
  update: number
  delete: number
}

export interface DashDatabase {
  id: string
  name: string
  engine_type: string
  is_active: boolean
  interval_seconds: number
  last_scan_at: string | null
  scan_errors_24h: number
  last_scan_error?: string
  changes_24h: number
  changes_prev_24h: number
  schema_changes_7d: number
  anomalies_7d: number
  daily: DashDay[]
}

export interface DashAttention {
  kind: 'never_scanned' | 'stale' | 'scan_errors' | 'anomalies' | 'dump_failed' | 'schedule_failed' | 'destination_failed' | 'share_requests'
  severity: 'error' | 'warning' | 'info'
  database_id?: string
  database_name?: string
  count: number
  minutes?: number
  detail?: string
  href: string
}

export interface DashDumps {
  running: number
  succeeded_7d: number
  failed_7d: number
  stored_bytes: number
  last_exports: { database_id: string; database_name: string; job_id: string; status: string; at: string | null; bytes: number; anonymized: boolean }[]
  schedules: number
  schedules_failing: number
  destinations: number
  destinations_failing: number
  pending_requests: number
}

export interface Dashboard {
  days: number
  now: string
  databases: DashDatabase[]
  top_tables: { database_id: string; database_name: string; table: string; changes: number }[]
  recent: { id: string; database_id: string; database_name: string; table: string; change_type: 'INSERT' | 'UPDATE' | 'DELETE'; primary_key: string; detected_at: string }[]
  attention: DashAttention[]
  dumps: DashDumps | null
}

export const dashboardApi = { get: (days: number) => api.get<Dashboard>(`/dashboard?days=${days}`) }
