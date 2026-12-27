// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export type Role = 'viewer' | 'editor' | 'admin'

export interface CurrentUser {
  username: string
  must_change_password: boolean
  role: Role
  totp_enabled: boolean
  recovery_codes_left: number
}

export interface AppUser {
  id: string
  username: string
  must_change_password: boolean
  role: Role
  totp_enabled: boolean
  created_at: string
}

export type LoginResult = { status: 'ok' } | { status: 'totp_required'; challenge: string }

export const authApi = {
  login: (username: string, password: string) => api.post<LoginResult>('/auth/login', { username, password }),
  login2fa: (challenge: string, factor: { code?: string; recovery_code?: string }) =>
    api.post<{ status: string }>('/auth/login/2fa', { challenge, ...factor }),
  logout: () => api.post<{ status: string }>('/auth/logout'),
  me: () => api.get<CurrentUser>('/auth/me'),
  changePassword: (currentPassword: string, newPassword: string) =>
    api.post<{ status: string }>('/auth/change-password', { current_password: currentPassword, new_password: newPassword }),
}

export const usersApi = {
  list: () => api.get<AppUser[]>('/users'),
  create: (username: string, tempPassword: string, role: Role) =>
    api.post<{ id: string }>('/users', { username, temp_password: tempPassword, role }),
  setRole: (id: string, role: Role) => api.put<{ status: string }>(`/users/${id}/role`, { role }),
  remove: (id: string) => api.delete<{ status: string }>(`/users/${id}`),
  reset2fa: (id: string) => api.delete<{ status: string }>(`/users/${id}/2fa`),
}

export const twoFactorApi = {
  setup: () => api.post<{ secret: string; uri: string }>('/auth/2fa/setup'),
  enable: (code: string) => api.post<{ recovery_codes: string[] }>('/auth/2fa/enable', { code }),
  disable: (input: { password: string; code?: string; recovery_code?: string }) =>
    api.post<{ status: string }>('/auth/2fa/disable', input),
}
