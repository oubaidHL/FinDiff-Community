// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface AuditEntry {
  id: string
  actor_id: string
  actor_name: string
  method: string
  route: string
  params: string // JSON object of URL params
  body: string // redacted JSON request body, '' if none
  status: number
  created_at: string
}

export interface AuditPage {
  entries: AuditEntry[]
  total: number
}

export interface AuditListOptions {
  limit?: number
  offset?: number
  actor?: string
  method?: string
  route?: string
  outcome?: string // ok | denied | failed
  from?: string // RFC3339
  to?: string // RFC3339
}

export const auditApi = {
  list: (opts?: AuditListOptions) => {
    const params = new URLSearchParams()
    for (const [k, v] of Object.entries(opts ?? {})) {
      if (v !== undefined && v !== '' && v !== 0) params.set(k, String(v))
    }
    const qs = params.toString()
    return api.get<AuditPage>(`/audit-log${qs ? `?${qs}` : ''}`)
  },
}
