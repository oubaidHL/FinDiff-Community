// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export type RequestStatus = 'pending' | 'approved' | 'rejected' | 'cancelled'

export interface Shareable {
  job_id: string
  database_name: string
  engine_type: string
  kind: string
  tables: number
  rows: number
  bytes: number
  created_at: string
}

export interface ShareRequest {
  id: string
  job_id: string
  database_name: string
  requested_by: string
  reason: string
  ttl_hours: number
  max_downloads: number
  recipient_email: string
  status: RequestStatus
  decided_by: string
  decided_at: string | null
  decision_note: string
  link_available: boolean
  created_at: string
}

export const shareRequestsApi = {
  shareable: () => api.get<Shareable[]>('/share-requests/shareable'),
  mine: () => api.get<ShareRequest[]>('/share-requests/mine'),
  create: (input: { job_id: string; reason: string; ttl_hours: number; max_downloads: number; recipient_email?: string }) => api.post<{ id: string }>('/share-requests', input),
  cancel: (id: string) => api.post<void>(`/share-requests/${id}/cancel`),
  // Returns the link once; a second call fails.
  revealLink: (id: string) => api.post<{ url: string }>(`/share-requests/${id}/link`),

  // administrators
  list: (status?: RequestStatus) => api.get<ShareRequest[]>(`/share-requests${status ? `?status=${status}` : ''}`),
  approve: (id: string, input: { note?: string; ttl_hours?: number; max_downloads?: number }) => api.post<ShareRequest>(`/share-requests/${id}/approve`, input),
  reject: (id: string, note: string) => api.post<void>(`/share-requests/${id}/reject`, { note }),
}
