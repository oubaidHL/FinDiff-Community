// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export type DestinationKind = 's3' | 'azure' | 'sftp' | 'folder'

export interface DestinationConfig {
  kind: DestinationKind
  prefix?: string
  endpoint?: string
  region?: string
  bucket?: string
  access_key?: string
  secret_key?: string
  path_style?: boolean
  account?: string
  account_key?: string
  container?: string
  host?: string
  port?: number
  user?: string
  password?: string
  private_key?: string
  host_key?: string
  remote_dir?: string
  path?: string
}

export interface Destination {
  id: string
  name: string
  kind: DestinationKind
  keep_last: number
  last_status: '' | 'ok' | 'error'
  last_error: string
  last_at: string | null
  created_by: string
  config: DestinationConfig
  secrets_set: Record<string, boolean>
}

export interface DestinationInput {
  name: string
  keep_last: number
  config: DestinationConfig
}

export const destinationsApi = {
  list: () => api.get<Destination[]>('/dump-destinations'),
  create: (i: DestinationInput) => api.post<{ id: string; note: string }>('/dump-destinations', i),
  update: (id: string, i: DestinationInput) => api.put<{ id: string; note: string }>(`/dump-destinations/${id}`, i),
  remove: (id: string) => api.delete<void>(`/dump-destinations/${id}`),
  test: (config: DestinationConfig, id?: string) => api.post<{ ok: boolean; error?: string; host_key?: string }>('/dump-destinations/test', { id, config }),
  send: (jobId: string, destinationId: string) => api.post<{ job_id: string }>(`/dump-jobs/${jobId}/send`, { destination_id: destinationId }),
}
