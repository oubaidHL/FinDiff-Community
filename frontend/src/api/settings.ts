// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface WebhookChannel {
  id: string
  type: 'slack' | 'teams' | 'smtp' | 'generic_http' | 'pagerduty' | 'opsgenie'
  enabled: boolean
  name: string
  webhook_url?: string
  headers?: Record<string, string>
  smtp_host?: string
  smtp_port?: number
  smtp_username?: string
  smtp_password_encrypted?: string
  smtp_from?: string
  smtp_to?: string[]
  delivery?: 'immediate' | 'digest'
  batch?: boolean // generic_http: one POST per batch instead of per event
  api_key_encrypted?: string // pagerduty / opsgenie key; plaintext on the way in, never returned
  endpoint_url?: string
}

export interface AlertRule {
  id: string
  name: string
  enabled: boolean
  database_ids?: string[]
  table_names?: string[]
  group_ids?: string[]
  change_types?: string[]
  channel_ids?: string[]
  include_expected?: boolean
}

export interface RetentionSettings {
  retention_days: number
  export_before_prune: boolean
  export_dir: string
}

export interface PruneResult {
  RetentionDays: number
  DiffEventsDeleted: number
  SnapshotsDeleted: number
  SnapshotRowsDeleted: number
  ExportedFile: string
}

export interface RetentionArchive {
  name: string
  bytes: number
  created_at: string
}

export interface AISettings {
  provider: string
  base_url: string
  model: string
  enabled: boolean
  has_key: boolean
  chat_retention_days: number
  max_upload_mb: number
}

export interface SaveAISettingsInput {
  provider: string
  base_url: string
  model: string
  enabled: boolean
  api_key?: string
  chat_retention_days?: number
  max_upload_mb?: number
}

export const settingsApi = {
  listWebhooks: () => api.get<WebhookChannel[]>('/settings/webhooks'),
  saveWebhooks: (channels: WebhookChannel[]) => api.put<{ status: string }>('/settings/webhooks', channels),
  testWebhook: (channel: WebhookChannel) => api.post<{ status: string }>('/settings/webhooks/test', channel),
  listAlertRules: () => api.get<AlertRule[]>('/settings/alert-rules'),
  saveAlertRules: (rules: AlertRule[]) => api.put<{ status: string }>('/settings/alert-rules', rules),
  flushDigests: () => api.post<{ delivered: number; pending: number }>('/settings/alerts/flush-digests'),

  getRetention: () => api.get<RetentionSettings>('/settings/retention'),
  saveRetention: (input: RetentionSettings) => api.put<{ status: string }>('/settings/retention', input),
  listArchives: () => api.get<RetentionArchive[]>('/settings/retention/archives'),
  archiveUrl: (name: string) => `/api/settings/retention/archives/${encodeURIComponent(name)}`,
  pruneNow: () => api.post<PruneResult>('/settings/retention/prune'),

  getAI: () => api.get<AISettings>('/settings/ai'),
  saveAI: (input: SaveAISettingsInput) => api.put<{ status: string }>('/settings/ai', input),
}

export interface AISummaryConfig {
  enabled: boolean
  include_values: boolean
  language: 'en' | 'fr'
  hour: number
}

export interface AISummaryPreview {
  summary: string
  nothing_to_report: boolean
  sent?: boolean
}

export const aiSummaryApi = {
  get: () => api.get<AISummaryConfig>('/settings/ai-summary'),
  save: (cfg: AISummaryConfig) => api.put<{ status: string }>('/settings/ai-summary', cfg),
  preview: (databaseId: string, send: boolean) =>
    api.post<AISummaryPreview>('/settings/ai-summary/preview', { database_id: databaseId, send }),
}
