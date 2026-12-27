// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export type AnomalyKind = 'ANOMALY_VOLUME_SPIKE' | 'ANOMALY_UNUSUAL_HOUR'

export interface Anomaly {
  id: string
  database_id: string
  table_name: string
  kind: AnomalyKind
  observed: number
  typical: number // -1 when not applicable
  detail: string
  detected_at: string
}

export const anomaliesApi = {
  list: (databaseId: string, opts: { limit?: number; offset?: number; kind?: string } = {}) => {
    const p = new URLSearchParams()
    if (opts.limit) p.set('limit', String(opts.limit))
    if (opts.offset) p.set('offset', String(opts.offset))
    if (opts.kind) p.set('kind', opts.kind)
    const qs = p.toString()
    return api.get<{ anomalies: Anomaly[]; total: number }>(`/databases/${databaseId}/anomalies${qs ? `?${qs}` : ''}`)
  },
}
