// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface IntegrityIssue {
  FromTable: string
  FromColumn: string
  ToTable: string
  ToColumn: string
  OrphanedRows: number
}

export interface CoverageFinding {
  Kind: 'no_primary_key' | 'unmonitored_parent'
  Table: string
  Detail: string
  Other: string
}

export interface InvalidObject {
  Owner: string
  ObjectName: string
  ObjectType: string
}

export interface InvalidObjectsResult {
  Supported: boolean
  Objects: InvalidObject[] | null
}

export const healthApi = {
  checkIntegrity: (databaseId: string) => api.get<IntegrityIssue[]>(`/databases/${databaseId}/integrity-check`),
  checkCoverage: (databaseId: string) => api.get<CoverageFinding[]>(`/databases/${databaseId}/coverage-check`),
  checkInvalidObjects: (databaseId: string) => api.get<InvalidObjectsResult>(`/databases/${databaseId}/invalid-objects`),
}
