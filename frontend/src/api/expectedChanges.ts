// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface ExpectedChange {
  id: string
  database_id: string
  table_name?: string
  description: string
  expected_from: string
  expected_to: string
  status: 'open' | 'matched' | 'expired'
  created_by?: string
  created_at: string
}

export interface CreateExpectedChangeInput {
  database_id: string
  table_name?: string
  description: string
  expected_from: string // RFC3339
  expected_to: string // RFC3339
}

export const expectedChangesApi = {
  list: (databaseId: string) => api.get<ExpectedChange[]>(`/expected-changes?database_id=${databaseId}`),
  create: (input: CreateExpectedChangeInput) => api.post<{ id: string }>('/expected-changes', input),
  remove: (id: string) => api.delete<{ status: string }>(`/expected-changes/${id}`),
}
