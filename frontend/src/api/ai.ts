// SPDX-License-Identifier: AGPL-3.0-only

import { api, ApiError } from './client'
import { SSEParser } from '@/lib/sse'

export interface ProfileSuggestion {
  business_label: string
  category_position: string
  description: string
}

export interface AIConversation {
  id: string
  title: string
  database_id?: string
  created_at: string
  updated_at: string
}

export interface AIMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  created_at: string
}

export interface AIAttachment {
  id: string
  message_id?: string
  filename: string
  content_type: string
  size_bytes: number
  readable: boolean
  created_at: string
}

export interface AIConversationDetail extends AIConversation {
  messages: AIMessage[]
  attachments: AIAttachment[]
}

export const aiApi = {
  autoProfile: (databaseId: string, tableName: string, language?: string) =>
    api.post<ProfileSuggestion>(`/databases/${databaseId}/ai/auto-profile`, { table_name: tableName, language }),

  listConversations: () => api.get<AIConversation[]>('/ai/conversations'),
  createConversation: (databaseId?: string) => api.post<{ id: string }>('/ai/conversations', { database_id: databaseId }),
  getConversation: (id: string) => api.get<AIConversationDetail>(`/ai/conversations/${id}`),
  renameConversation: (id: string, title: string) => api.put<{ status: string }>(`/ai/conversations/${id}`, { title }),
  deleteConversation: (id: string) => api.delete<{ status: string }>(`/ai/conversations/${id}`),
  sendMessage: (conversationId: string, question: string, language?: string) =>
    api.post<{ message_id: string; answer: string }>(`/ai/conversations/${conversationId}/messages`, { question, language }),

  // Streaming variant of sendMessage: onDelta receives the answer piece by piece
  // and the promise resolves with the final, persisted message. `signal` aborts
  // the request (the server then cancels the model call and saves nothing).
  // An ApiError with status 0 means the stream ended before a final message.
  sendMessageStream: async (
    conversationId: string,
    question: string,
    language: string | undefined,
    onDelta: (text: string) => void,
    signal?: AbortSignal,
  ): Promise<{ message_id: string; answer: string }> => {
    const res = await fetch(`/api/ai/conversations/${conversationId}/messages?stream=1`, {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ question, language }),
      signal,
    })
    if (!res.ok) {
      let message = res.statusText
      try {
        const body = await res.json()
        if (body?.error) message = body.error
      } catch {
        // no JSON body
      }
      throw new ApiError(res.status, message)
    }
    if (!res.body) throw new ApiError(0, 'streaming is not supported by this browser')

    const reader = res.body.getReader()
    const decoder = new TextDecoder()
    const parser = new SSEParser()
    let final: { message_id: string; answer: string } | null = null
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      for (const ev of parser.push(decoder.decode(value, { stream: true }))) {
        const data = JSON.parse(ev.data)
        if (ev.event === 'delta') onDelta(data.text)
        else if (ev.event === 'error') throw new ApiError(502, data.error)
        else if (ev.event === 'done') final = data
      }
    }
    if (!final) throw new ApiError(0, 'the answer was interrupted before it finished')
    return final
  },

  uploadAttachment: async (conversationId: string, file: File): Promise<AIAttachment> => {
    const res = await fetch(`/api/ai/conversations/${conversationId}/attachments?filename=${encodeURIComponent(file.name)}`, {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': file.type || 'application/octet-stream' },
      body: file,
    })
    if (!res.ok) {
      let message = res.statusText
      try {
        const body = await res.json()
        if (body?.error) message = body.error
      } catch {
        // no JSON body
      }
      throw new ApiError(res.status, message)
    }
    return res.json()
  },
}
