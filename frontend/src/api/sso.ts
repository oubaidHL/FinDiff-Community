// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'
import type { Role } from './auth'

export interface SSOConfig {
  enabled: boolean
  issuer: string
  client_id: string
  client_secret?: string // only ever sent, never received
  has_secret?: boolean
  button_label: string
  scopes: string[]
  allowed_domains: string[]
  auto_provision: boolean
  default_role: Role
  link_by_verified_email: boolean
  groups_claim: string
  admin_groups: string[]
  editor_groups: string[]
  viewer_groups: string[]
  deny_unmapped: boolean
}

export const ssoApi = {
  publicConfig: () => api.get<{ enabled: boolean; label?: string }>('/auth/oidc/config'),
  loginUrl: '/api/auth/oidc/login',
  get: () => api.get<{ config: SSOConfig; redirect_uri: string }>('/settings/sso'),
  save: (c: SSOConfig) => api.put<void>('/settings/sso', c),
  test: (issuer: string) => api.post<{ status: string; authorization_endpoint: string; token_endpoint: string }>('/settings/sso/test', { issuer }),
}

// Splits "a, b\nc" into trimmed, non-empty, de-duplicated items (case-insensitive).
export function splitList(text: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const part of text.split(/[\n,;]+/)) {
    const v = part.trim()
    if (v && !seen.has(v.toLowerCase())) {
      seen.add(v.toLowerCase())
      out.push(v)
    }
  }
  return out
}

// Error codes the server puts in /login?sso_error=… (the only thing the page trusts from the URL).
export const SSO_ERROR_CODES = ['disabled', 'provider', 'state', 'token', 'domain', 'denied', 'no_account', 'conflict'] as const
export function knownSSOError(code: string | null): (typeof SSO_ERROR_CODES)[number] | null {
  return (SSO_ERROR_CODES as readonly string[]).includes(code ?? '') ? (code as (typeof SSO_ERROR_CODES)[number]) : null
}
