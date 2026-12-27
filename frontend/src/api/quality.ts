// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export type QualityKind = 'unique' | 'not_null' | 'range'

export interface QualityRule {
  id: string
  database_id: string
  name: string
  table: string
  kind: QualityKind
  columns: string[]
  min: number | null
  max: number | null
  enabled: boolean
  last_status: 'PENDING' | 'PASS' | 'FAIL' | 'ERROR'
  last_count: number
  last_error: string
  last_run_at: string | null
}

export interface QualityRuleInput {
  name?: string
  table: string
  kind: QualityKind
  columns: string[]
  min?: number | null
  max?: number | null
}

export const qualityApi = {
  list: (databaseId: string) => api.get<QualityRule[]>(`/databases/${databaseId}/quality-rules`),
  create: (databaseId: string, input: QualityRuleInput) => api.post<{ id: string }>(`/databases/${databaseId}/quality-rules`, input),
  run: (databaseId: string) => api.post<QualityRule[]>(`/databases/${databaseId}/quality-rules/run`),
  setEnabled: (id: string, enabled: boolean) => api.put<void>(`/quality-rules/${id}/enabled`, { enabled }),
  remove: (id: string) => api.delete<void>(`/quality-rules/${id}`),
}

// Parses a numeric text field: '' means "no bound" (null); anything else must be a finite number.
export function parseBound(text: string): number | null | undefined {
  const v = text.trim()
  if (v === '') return null
  const n = Number(v)
  return Number.isFinite(n) ? n : undefined // undefined = invalid
}
