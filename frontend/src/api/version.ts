// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface VersionStatus {
  enabled: boolean
  current: string
  latest: string
  update_available: boolean
  released?: string
  notes?: string
  url?: string
  checked_at: string | null
  error?: string
  build?: { go: string; platform: string; commit?: string }
}

export const versionApi = {
  get: () => api.get<VersionStatus>('/version'),
  check: () => api.post<VersionStatus>('/version/check'),
}
