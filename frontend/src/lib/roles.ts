// SPDX-License-Identifier: AGPL-3.0-only

import type { CurrentUser, Role } from '@/api/auth'

const RANK: Record<Role, number> = { viewer: 1, editor: 2, admin: 3 }

// UI-only convenience for hiding controls the server would reject anyway.
// The server is the enforcement point (requireRole in the API); never rely on
// this for security.
export function hasRole(user: CurrentUser | null | undefined, min: Role): boolean {
  return !!user && (RANK[user.role] ?? 0) >= RANK[min]
}
