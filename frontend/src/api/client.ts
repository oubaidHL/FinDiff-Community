// SPDX-License-Identifier: AGPL-3.0-only

export class ApiError extends Error {
  status: number
  // Parsed JSON error body, for callers that need more than the message
  // (e.g. the 2FA step's `restart` flag).
  body?: Record<string, unknown>
  constructor(status: number, message: string, body?: Record<string, unknown>) {
    super(message)
    this.status = status
    this.body = body
  }
}

// Fired when the server no longer knows this session (it expired, or FinDiff
// restarted), so the app can go back to the sign-in page instead of showing
// every list as empty. Sign-in calls answer 401 for a wrong password.
export const SIGNED_OUT_EVENT = 'findiff:signed-out'
const isOwnSessionPath = (path: string) => !path.startsWith('/auth/') && !path.startsWith('/shared/')

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`/api${path}`, {
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    ...init,
  })

  if (!res.ok) {
    if (res.status === 401 && isOwnSessionPath(path)) window.dispatchEvent(new Event(SIGNED_OUT_EVENT))
    let message = res.statusText
    let body: Record<string, unknown> | undefined
    try {
      body = await res.json()
      if (typeof body?.error === 'string') message = body.error
    } catch {
      // response had no JSON body; fall back to statusText
    }
    throw new ApiError(res.status, message, body)
  }

  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

export const api = {
  get: <T>(path: string) => request<T>(path),
  post: <T>(path: string, body?: unknown) =>
    request<T>(path, { method: 'POST', body: body ? JSON.stringify(body) : undefined }),
  put: <T>(path: string, body?: unknown) =>
    request<T>(path, { method: 'PUT', body: body ? JSON.stringify(body) : undefined }),
  delete: <T>(path: string) => request<T>(path, { method: 'DELETE' }),
}
