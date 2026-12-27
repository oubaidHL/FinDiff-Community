// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export type SchemaChangeKind =
  | 'TABLE_ADDED'
  | 'TABLE_DROPPED'
  | 'COLUMN_ADDED'
  | 'COLUMN_DROPPED'
  | 'COLUMN_TYPE_CHANGED'
  | 'PRIMARY_KEY_CHANGED'

export const SCHEMA_CHANGE_KINDS: SchemaChangeKind[] = [
  'TABLE_ADDED',
  'TABLE_DROPPED',
  'COLUMN_ADDED',
  'COLUMN_DROPPED',
  'COLUMN_TYPE_CHANGED',
  'PRIMARY_KEY_CHANGED',
]

export interface SchemaChange {
  id: string
  database_id: string
  table_name: string
  kind: SchemaChangeKind
  column_name: string
  old_value: string
  new_value: string
  detected_at: string
}

export interface SchemaChangesPage {
  changes: SchemaChange[]
  total: number
}

export const schemaChangesApi = {
  list: (databaseId: string, opts: { limit?: number; offset?: number; kind?: string; tableName?: string } = {}) => {
    const p = new URLSearchParams()
    if (opts.limit) p.set('limit', String(opts.limit))
    if (opts.offset) p.set('offset', String(opts.offset))
    if (opts.kind) p.set('kind', opts.kind)
    if (opts.tableName) p.set('table_name', opts.tableName)
    const qs = p.toString()
    return api.get<SchemaChangesPage>(`/databases/${databaseId}/schema-changes${qs ? `?${qs}` : ''}`)
  },
}
