// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface MonitoredDatabase {
  id: string
  name: string
  engine_type: string
  snapshot_interval_seconds: number
  is_active: boolean
  created_at: string
}

export interface ColumnMetadata {
  SchemaName: string
  TableName: string
  ColumnName: string
  DataType: string
}

export interface TableMetadata {
  SchemaName: string
  TableName: string
  Columns: ColumnMetadata[]
}

export interface CreateDatabaseInput {
  name: string
  engine_type: string
  connection_string: string
  snapshot_interval_seconds?: number
}

export interface UpdateDatabaseInput {
  name: string
  connection_string?: string // omitted/empty = keep the stored one unchanged
  snapshot_interval_seconds: number
  is_active: boolean
}

export interface ReadOnlyRoleSql {
  engine: string
  sql?: string
  note?: string
}

export interface TableScanFootprint {
  table_name: string
  strategy: string
  run_count: number
  avg_duration_ms: number
  last_duration_ms: number
  total_rows_scanned: number
  last_run_at: string
  last_error?: string
}

export const databasesApi = {
  list: () => api.get<MonitoredDatabase[]>('/databases'),
  create: (input: CreateDatabaseInput) => api.post<{ id: string }>('/databases', input),
  update: (id: string, input: UpdateDatabaseInput) => api.put<{ status: string }>(`/databases/${id}`, input),
  remove: (id: string) => api.delete<{ status: string }>(`/databases/${id}`),
  testConnection: (id: string) => api.post<{ status: string }>(`/databases/${id}/test-connection`),
  scanMetadata: (id: string) => api.get<TableMetadata[]>(`/databases/${id}/metadata`),
  readOnlyRoleSql: (id: string, scope: 'monitored' | 'all') =>
    api.get<ReadOnlyRoleSql>(`/databases/${id}/readonly-role-sql?scope=${scope}`),
  scanFootprint: (id: string, days = 7) => api.get<TableScanFootprint[]>(`/databases/${id}/scan-footprint?days=${days}`),
}
