// SPDX-License-Identifier: AGPL-3.0-only

import type { ReactElement } from 'react'
import { render } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { vi } from 'vitest'
import { AuthProvider } from '@/hooks/useAuth'

export interface Call {
  method: string
  path: string
  body: unknown
  // Unanswered until the test calls this, so a test decides the order of the answers.
  answer: (body: unknown, status?: number) => void
}

// Replaces fetch. `routes` answers "GET /path" at once; every other call waits in `calls`.
export function fakeApi(routes: Record<string, unknown>) {
  const calls: Call[] = []
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    const path = String(url).replace(/^\/api/, '').split('?')[0]
    return new Promise<Response>((resolve) => {
      const call: Call = {
        method,
        path,
        body: typeof init?.body === 'string' ? JSON.parse(init.body) : undefined,
        answer: (body, status = 200) => resolve(new Response(JSON.stringify(body), { status })),
      }
      calls.push(call)
      const key = `${method} ${path}`
      if (key in routes) call.answer(routes[key])
    })
  })
  return {
    calls,
    find: (method: string, path: string) => {
      const found = calls.filter((c) => c.method === method && c.path === path)
      if (found.length === 0) throw new Error(`no call ${method} ${path}; seen: ${calls.map((c) => `${c.method} ${c.path}`).join(', ')}`)
      return found[found.length - 1]
    },
  }
}

export const admin = { username: 'admin', role: 'admin', must_change_password: false, totp_enabled: false }
export const twoDatabases = ['prod', 'staging'].map((id) => ({ id, name: id, engine_type: 'sqlite', snapshot_interval_seconds: 900, is_active: true, created_at: '2026-01-01T00:00:00Z' }))

export function renderPage(page: ReactElement, url = '/') {
  return render(
    <MemoryRouter initialEntries={[url]}>
      <AuthProvider>{page}</AuthProvider>
    </MemoryRouter>,
  )
}

// Long enough for answers that must be ignored to have been handled.
export const settle = () => new Promise((r) => setTimeout(r, 30))
