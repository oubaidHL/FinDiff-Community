// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface DriftRowDiff {
  RowKey: string
  ChangeType: 'INSERT' | 'UPDATE' | 'DELETE'
  OldValuesJSON: string
  NewValuesJSON: string
}

export interface TableDrift {
  TableName: string
  Error: string
  Rows: DriftRowDiff[]
  OnlyMonitoredIn: '' | 'A' | 'B'
}

export const driftApi = {
  compare: (databaseAId: string, databaseBId: string) =>
    api.get<TableDrift[]>(`/drift?database_a=${databaseAId}&database_b=${databaseBId}`),
}

export type DriftWatchStatus = 'PENDING' | 'OK' | 'DRIFT' | 'ERROR'

export interface DriftWatch {
  id: string
  name: string
  database_a_id: string
  database_b_id: string
  interval_minutes: number
  enabled: boolean
  last_run_at: string | null
  last_status: DriftWatchStatus
  last_diff_count: number
  last_summary_json: string
  last_error: string
  created_at: string
}

export interface DriftWatchInput {
  name: string
  database_a_id: string
  database_b_id: string
  interval_minutes: number
  enabled?: boolean
}

export const driftWatchesApi = {
  list: () => api.get<DriftWatch[]>('/drift-watches'),
  create: (input: DriftWatchInput) => api.post<{ id: string }>('/drift-watches', input),
  update: (id: string, input: DriftWatchInput) => api.put<{ status: string }>(`/drift-watches/${id}`, input),
  remove: (id: string) => api.delete<{ status: string }>(`/drift-watches/${id}`),
  run: (id: string) => api.post<DriftWatch>(`/drift-watches/${id}/run`),
}
