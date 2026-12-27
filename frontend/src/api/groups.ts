// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface TableGroup {
  id: string
  name: string
  description: string
}

export const groupsApi = {
  list: (databaseId: string) => api.get<TableGroup[]>(`/databases/${databaseId}/groups`),
  create: (databaseId: string, name: string, description: string) =>
    api.post<{ id: string }>(`/databases/${databaseId}/groups`, { name, description }),
  update: (groupId: string, name: string, description: string) =>
    api.put<{ status: string }>(`/groups/${groupId}`, { name, description }),
  remove: (groupId: string) => api.delete<{ status: string }>(`/groups/${groupId}`),
  suggest: (databaseId: string) => api.get<string[][]>(`/databases/${databaseId}/suggest-groups`),
}
