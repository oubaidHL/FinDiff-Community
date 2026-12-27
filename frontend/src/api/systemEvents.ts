// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface AppEvent {
  ID: string
  EventType: string
  SourceModule: string
  Severity: 'INFO' | 'WARN' | 'ERROR'
  DatabaseID: string | null
  Message: string
  MetadataJSON: string
  CreatedAt: string
}

export interface AppEventsPage {
  events: AppEvent[]
  total: number
}

export interface AppEventListOptions {
  limit?: number
  offset?: number
  eventType?: string
  sourceModule?: string
  severity?: string
  databaseId?: string
  from?: string // RFC3339
  to?: string // RFC3339
}

export const systemEventsApi = {
  list: (opts?: AppEventListOptions) => {
    const params = new URLSearchParams()
    if (opts?.limit) params.set('limit', String(opts.limit))
    if (opts?.offset) params.set('offset', String(opts.offset))
    if (opts?.eventType) params.set('event_type', opts.eventType)
    if (opts?.sourceModule) params.set('source_module', opts.sourceModule)
    if (opts?.severity) params.set('severity', opts.severity)
    if (opts?.databaseId) params.set('database_id', opts.databaseId)
    if (opts?.from) params.set('from', opts.from)
    if (opts?.to) params.set('to', opts.to)
    const qs = params.toString()
    return api.get<AppEventsPage>(`/system-events${qs ? `?${qs}` : ''}`)
  },
}
