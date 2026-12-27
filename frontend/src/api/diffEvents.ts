// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface DiffEvent {
  ID: string
  DatabaseID: string
  TableName: string
  CategoryPosition: string
  ChangeType: 'INSERT' | 'UPDATE' | 'DELETE'
  RowPrimaryKey: string
  OldValuesJSON: string
  NewValuesJSON: string
  DetectedAt: string
  Expected: boolean
  ExpectedChangeID: string
  // Review workflow. Optional because events pushed over the WebSocket carry
  // none of it (a brand-new event is open, unassigned, uncommented).
  ReviewStatus?: 'open' | 'acknowledged'
  Assignee?: string
  TicketRef?: string
  AcknowledgedBy?: string
  CommentCount?: number
}

export interface SnapshotResult {
  table_name: string
  row_count: number
  diff_count: number
  first_ever: boolean
  unchanged: boolean
  error?: string
}

export interface DiffEventsPage {
  events: DiffEvent[]
  total: number
}

export interface DiffEventListOptions {
  limit?: number
  offset?: number
  changeType?: string
  tableName?: string
  rowKey?: string // with tableName: the history of exactly one row
  from?: string // RFC3339
  to?: string // RFC3339
  expected?: boolean
  review?: 'open' | 'acknowledged'
  assignee?: string
}

function filterParams(opts?: DiffEventListOptions) {
  const params = new URLSearchParams()
  if (opts?.limit) params.set('limit', String(opts.limit))
  if (opts?.offset) params.set('offset', String(opts.offset))
  if (opts?.changeType) params.set('change_type', opts.changeType)
  if (opts?.tableName) params.set('table_name', opts.tableName)
  if (opts?.rowKey) params.set('row_key', opts.rowKey)
  if (opts?.from) params.set('from', opts.from)
  if (opts?.to) params.set('to', opts.to)
  if (opts?.expected !== undefined) params.set('expected', String(opts.expected))
  if (opts?.review) params.set('review', opts.review)
  if (opts?.assignee) params.set('assignee', opts.assignee)
  return params
}

export const diffEventsApi = {
  list: (databaseId: string, opts?: DiffEventListOptions) => {
    const qs = filterParams(opts).toString()
    return api.get<DiffEventsPage>(`/databases/${databaseId}/diff-events${qs ? `?${qs}` : ''}`)
  },
  // A plain URL, not a fetch: the browser downloads it via the server's
  // Content-Disposition header. Pagination is ignored by the export.
  exportCsvUrl: (databaseId: string, opts?: DiffEventListOptions) => {
    const qs = filterParams({ ...opts, limit: undefined, offset: undefined }).toString()
    return `/api/databases/${databaseId}/diff-events/export${qs ? `?${qs}` : ''}`
  },
  triggerSnapshot: (databaseId: string) => api.post<SnapshotResult[]>(`/databases/${databaseId}/snapshot`),
}
