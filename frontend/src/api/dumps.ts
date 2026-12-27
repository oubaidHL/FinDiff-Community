// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'
import type { AnonymizeOptions } from './anonymize'

export type DumpKind = 'export' | 'import' | 'upload' | 'send'
export type DumpStatus = 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled'

export interface DumpJob {
  id: string
  kind: DumpKind
  database_id: string
  database_name: string
  engine_type: string
  status: DumpStatus
  options_json: string
  tables_total: number
  tables_done: number
  rows_done: number
  current_table: string
  has_file: boolean
  file_bytes: number
  source_job_id: string
  schedule_id: string
  created_by: string
  error: string
  created_at: string
  started_at: string | null
  finished_at: string | null
}

export interface DumpLog {
  seq: number
  ts: string
  level: 'info' | 'warn' | 'error'
  message: string
}

export interface DumpProgress {
  tables_total: number
  tables_done: number
  rows_done: number
  current_table: string
}

export interface DumpSchedule {
  id: string
  name: string
  kind: 'export' | 'import'
  database_id: string
  source_database_id: string
  options_json: string
  interval_minutes: number
  keep_last: number
  enabled: boolean
  next_run_at: string
  last_run_at: string | null
  last_job_id: string
  last_status: string
  created_by: string
}

export interface DumpShare {
  id: string
  job_id: string
  recipient_email: string
  expires_at: string
  max_downloads: number
  downloads: number
  revoked_at: string | null
  created_by: string
  created_at: string
}

export interface ShareCreated {
  share: DumpShare
  url: string
  token: string
  mailed: boolean
}

export interface ShareInfo {
  database_name: string
  engine_type: string
  tables: number
  rows: number
  expires_at: string
  downloads_left: number
  needs_code: boolean
}

export interface ImportInput {
  source_job_id: string
  mode: 'append' | 'replace'
  dry_run: boolean
  skip_missing_tables: boolean
  create_missing?: boolean
  tables?: string[]
  confirm_name?: string
}

export interface ScheduleInput {
  name: string
  kind: 'export' | 'import'
  database_id: string
  source_database_id?: string
  options?: Record<string, unknown>
  interval_minutes: number
  first_run_at?: string
  keep_last?: number
  enabled: boolean
  confirm_name?: string
}

export const dumpsApi = {
  listJobs: (opts?: { databaseId?: string; kind?: string; limit?: number }) => {
    const p = new URLSearchParams()
    if (opts?.databaseId) p.set('database_id', opts.databaseId)
    if (opts?.kind) p.set('kind', opts.kind)
    if (opts?.limit) p.set('limit', String(opts.limit))
    const qs = p.toString()
    return api.get<DumpJob[]>(`/dump-jobs${qs ? `?${qs}` : ''}`)
  },
  getJob: (id: string) => api.get<DumpJob>(`/dump-jobs/${id}`),
  cancel: (id: string) => api.post<{ status: string }>(`/dump-jobs/${id}/cancel`),
  remove: (id: string) => api.delete<void>(`/dump-jobs/${id}`),
  downloadUrl: (id: string) => `/api/dump-jobs/${id}/download`,
  eventsUrl: (id: string) => `/api/dump-jobs/${id}/events`,

  startExport: (databaseId: string, tables?: string[], anonymize?: AnonymizeOptions, destinations?: string[]) =>
    api.post<{ job_id: string }>(`/databases/${databaseId}/exports`, {
      ...(tables && tables.length > 0 ? { tables } : {}),
      ...(anonymize ? { anonymize } : {}),
      ...(destinations && destinations.length > 0 ? { destinations } : {}),
    }),
  startImport: (databaseId: string, input: ImportInput) => api.post<{ job_id: string }>(`/databases/${databaseId}/imports`, input),
  // The dump file is the request body itself, streamed by the browser (no multipart buffering).
  upload: async (file: File): Promise<{ job_id: string }> => {
    const res = await fetch('/api/dumps/upload', { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/octet-stream' }, body: file })
    const body = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error(typeof body?.error === 'string' ? body.error : res.statusText)
    return body
  },

  importConnection: (databaseId: string) => api.get<{ enabled: boolean; engine_supported: boolean }>(`/databases/${databaseId}/import-connection`),
  setImportConnection: (databaseId: string, connectionString: string) =>
    api.put<{ enabled: boolean }>(`/databases/${databaseId}/import-connection`, { connection_string: connectionString }),

  listSchedules: () => api.get<DumpSchedule[]>('/dump-schedules'),
  createSchedule: (input: ScheduleInput) => api.post<{ id: string }>('/dump-schedules', input),
  updateSchedule: (id: string, input: Partial<ScheduleInput>) => api.put<void>(`/dump-schedules/${id}`, input),
  deleteSchedule: (id: string) => api.delete<void>(`/dump-schedules/${id}`),
  runSchedule: (id: string) => api.post<{ job_id: string }>(`/dump-schedules/${id}/run`),

  listShares: (jobId: string) => api.get<DumpShare[]>(`/dump-jobs/${jobId}/shares`),
  createShare: (jobId: string, input: { ttl_hours: number; max_downloads: number; recipient_email?: string }) =>
    api.post<ShareCreated>(`/dump-jobs/${jobId}/shares`, input),
  revokeShare: (id: string) => api.delete<void>(`/dump-shares/${id}`),

  // public (no account) endpoints used by the share page
  sharedInfo: (token: string) => api.get<ShareInfo>(`/shared/${encodeURIComponent(token)}`),
  sharedRequestCode: (token: string) => api.post<{ sent: boolean }>(`/shared/${encodeURIComponent(token)}/code`, {}),
  sharedAuthorize: (token: string, code: string) => api.post<{ url: string }>(`/shared/${encodeURIComponent(token)}/authorize`, { code }),
}
