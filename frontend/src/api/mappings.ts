// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface TableMapping {
  id: string
  raw_table_name: string
  business_label: string
  category_position: string
  description: string
  is_monitored: boolean
  is_ai_generated: boolean
  group_id?: string | null
  scan_strategy: string
  watermark_column?: string
  full_reconcile_every_n_runs: number
  snapshot_interval_seconds?: number | null
  large_table_ack: boolean
}

export interface ScanSettingsInput {
  scan_strategy: string
  watermark_column: string
  full_reconcile_every_n_runs: number
  snapshot_interval_seconds: number | null
  large_table_ack: boolean
}

export interface ColumnMapping {
  id: string
  raw_column_name: string
  business_label: string
  is_monitored: boolean
}

export interface UpsertTableMappingInput {
  business_label: string
  category_position: string
  description: string
  is_monitored: boolean
  is_ai_generated?: boolean
  group_id?: string | null
}

export interface UpsertColumnMappingInput {
  business_label: string
  is_monitored: boolean
}

export interface ImportResult {
  AppliedTables: number
  AppliedColumns: number
  Errors: string[] | null
}

export const mappingsApi = {
  listTableMappings: (databaseId: string) => api.get<TableMapping[]>(`/databases/${databaseId}/table-mappings`),
  upsertTableMapping: (databaseId: string, tableName: string, input: UpsertTableMappingInput) =>
    api.put<{ id: string }>(`/databases/${databaseId}/table-mappings/${encodeURIComponent(tableName)}`, input),
  updateScanSettings: (tableMappingId: string, input: ScanSettingsInput) =>
    api.put<{ status: string }>(`/table-mappings/${tableMappingId}/scan-settings`, input),
  listColumnMappings: (tableMappingId: string) => api.get<ColumnMapping[]>(`/table-mappings/${tableMappingId}/column-mappings`),
  upsertColumnMapping: (tableMappingId: string, columnName: string, input: UpsertColumnMappingInput) =>
    api.put<{ id: string }>(`/table-mappings/${tableMappingId}/column-mappings/${encodeURIComponent(columnName)}`, input),
  exportTemplateUrl: (databaseId: string, format: 'xlsx' | 'csv') => `/api/databases/${databaseId}/mapping-template?format=${format}`,
  importTemplate: async (databaseId: string, file: File): Promise<ImportResult> => {
    const formData = new FormData()
    formData.append('file', file)
    const res = await fetch(`/api/databases/${databaseId}/mapping-template`, {
      method: 'POST',
      credentials: 'include',
      body: formData,
    })
    if (!res.ok) {
      const body = await res.json().catch(() => ({}))
      throw new Error(body.error ?? res.statusText)
    }
    return res.json()
  },
}
