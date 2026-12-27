// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface EventComment {
  id: string
  event_id: string
  author: string
  body: string
  created_at: string
}

export interface ReviewPatch {
  status?: 'open' | 'acknowledged'
  assignee?: string
  ticket_ref?: string
}

export const reviewApi = {
  update: (eventId: string, patch: ReviewPatch) => api.put<{ status: string }>(`/diff-events/${eventId}/review`, patch),
  acknowledge: (ids: string[]) => api.post<{ acknowledged: number }>('/diff-events/acknowledge', { ids }),
  comments: (eventId: string) => api.get<EventComment[]>(`/diff-events/${eventId}/comments`),
  addComment: (eventId: string, body: string) => api.post<EventComment>(`/diff-events/${eventId}/comments`, { body }),
  assignable: () => api.get<string[]>('/users/assignable'),
}
