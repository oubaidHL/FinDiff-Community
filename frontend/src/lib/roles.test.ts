// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import type { CurrentUser } from '@/api/auth'
import { hasRole } from './roles'

const user = (role: CurrentUser['role']): CurrentUser => ({ username: 'u', must_change_password: false, role, totp_enabled: false, recovery_codes_left: 0 })

describe('hasRole', () => {
  it('grants higher roles everything lower roles can do', () => {
    expect(hasRole(user('admin'), 'viewer')).toBe(true)
    expect(hasRole(user('admin'), 'editor')).toBe(true)
    expect(hasRole(user('editor'), 'viewer')).toBe(true)
  })
  it('denies lower roles higher privileges', () => {
    expect(hasRole(user('viewer'), 'editor')).toBe(false)
    expect(hasRole(user('viewer'), 'admin')).toBe(false)
    expect(hasRole(user('editor'), 'admin')).toBe(false)
  })
  it('denies everything when nobody is logged in', () => {
    expect(hasRole(null, 'viewer')).toBe(false)
    expect(hasRole(undefined, 'viewer')).toBe(false)
  })
  it('denies an unknown role rather than treating it as admin', () => {
    expect(hasRole({ ...user('viewer'), role: 'root' as never }, 'viewer')).toBe(false)
  })
})
