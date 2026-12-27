// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export type AnonAction = 'keep' | 'null' | 'fixed' | 'mask' | 'hash' | 'fake'

export interface AnonRule {
  table: string
  column: string
  action: AnonAction
  value?: string
  keep?: number
  kind?: string
}

export interface AnonymizeOptions {
  template_id?: string
  rules?: AnonRule[]
}

export interface AnonTemplate {
  id: string
  name: string
  description: string
  rules: AnonRule[]
  builtin: boolean
  created_by?: string
}

export interface ColumnPlan {
  name: string
  type: string
  pk: boolean
  action: AnonAction
  rule: number
}

export interface TablePlan {
  table: string
  columns: ColumnPlan[]
  error?: string
}

export interface AnonPreview {
  table: string
  columns: ColumnPlan[]
  before: unknown[][]
  after: unknown[][]
  note?: string
}

export interface TemplateInput {
  name: string
  description: string
  rules: AnonRule[]
}

export const anonApi = {
  templates: () => api.get<{ templates: AnonTemplate[]; fake_kinds: string[] }>('/anonymization-templates'),
  createTemplate: (input: TemplateInput) => api.post<{ id: string }>('/anonymization-templates', input),
  updateTemplate: (id: string, input: TemplateInput) => api.put<void>(`/anonymization-templates/${id}`, input),
  deleteTemplate: (id: string) => api.delete<void>(`/anonymization-templates/${id}`),
  plan: (databaseId: string, anonymize: AnonymizeOptions, tables?: string[]) =>
    api.post<TablePlan[]>(`/databases/${databaseId}/anonymize/plan`, { anonymize, tables }),
  preview: (databaseId: string, anonymize: AnonymizeOptions, table: string) =>
    api.post<AnonPreview>(`/databases/${databaseId}/anonymize/preview`, { anonymize, table }),
}

export const emptyRule = (): AnonRule => ({ table: '', column: '', action: 'hash' })

// An anonymisation setting is usable once it points at a template or holds at least one rule.
export const anonReady = (a: AnonymizeOptions | null): boolean => !!a && (!!a.template_id || (a.rules ?? []).some((r) => r.column.trim() !== ''))

export const cleanAnon = (a: AnonymizeOptions): AnonymizeOptions => ({
  ...(a.template_id ? { template_id: a.template_id } : {}),
  ...((a.rules ?? []).filter((r) => r.column.trim() !== '').length > 0 ? { rules: (a.rules ?? []).filter((r) => r.column.trim() !== '') } : {}),
})
