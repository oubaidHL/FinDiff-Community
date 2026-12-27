// SPDX-License-Identifier: AGPL-3.0-only

// A plain URL, not a fetch call — the browser handles the download itself
// via the server's Content-Disposition header, same pattern as the existing
// mapping-template export (see api/mappings.ts's exportTemplateUrl).
export const reportsApi = {
  complianceReportUrl: (databaseId: string, from: string, to: string) =>
    `/api/reports/compliance?database_id=${encodeURIComponent(databaseId)}&from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`,
}

import { api } from './client'

export interface ReportSchedule {
  id: string
  name: string
  database_id: string
  frequency: 'weekly' | 'monthly'
  weekday: number
  day_of_month: number
  hour_utc: number
  recipients: string[]
  enabled: boolean
  next_run_at: string
  last_run_at: string | null
  last_status: string
  last_error: string
  last_period: string
}

export type ReportScheduleInput = Pick<ReportSchedule, 'name' | 'database_id' | 'frequency' | 'weekday' | 'day_of_month' | 'hour_utc' | 'recipients' | 'enabled'>

export const reportSchedulesApi = {
  list: () => api.get<ReportSchedule[]>('/report-schedules'),
  create: (input: ReportScheduleInput) => api.post<{ id: string }>('/report-schedules', input),
  update: (id: string, input: ReportScheduleInput) => api.put<void>(`/report-schedules/${id}`, input),
  remove: (id: string) => api.delete<void>(`/report-schedules/${id}`),
  runNow: (id: string) => api.post<{ status: string }>(`/report-schedules/${id}/run`),
}

// Parses "a@x.com, b@y.com; c@z.com" into addresses, ignoring blanks and duplicates (case-insensitive).
export function parseRecipients(text: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const part of text.split(/[\s,;]+/)) {
    const v = part.trim()
    if (v && !seen.has(v.toLowerCase())) {
      seen.add(v.toLowerCase())
      out.push(v)
    }
  }
  return out
}
