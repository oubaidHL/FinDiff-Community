// SPDX-License-Identifier: AGPL-3.0-only

import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { authApi, type CurrentUser } from '@/api/auth'
import { ApiError, SIGNED_OUT_EVENT } from '@/api/client'

interface AuthState {
  user: CurrentUser | null
  loading: boolean
  // The session ended by itself while the app was open (not a sign-out).
  expired: boolean
  // Resolves null when fully signed in, or { challenge } when the account also
  // needs a second factor (then call completeTwoFactor).
  login: (username: string, password: string) => Promise<{ challenge: string } | null>
  completeTwoFactor: (challenge: string, factor: { code?: string; recovery_code?: string }) => Promise<void>
  logout: () => Promise<void>
  refreshUser: () => Promise<void>
}

const AuthContext = createContext<AuthState | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<CurrentUser | null>(null)
  const [loading, setLoading] = useState(true)
  const [expired, setExpired] = useState(false)

  useEffect(() => {
    const onSignedOut = () => {
      setExpired(true)
      setUser(null)
    }
    window.addEventListener(SIGNED_OUT_EVENT, onSignedOut)
    return () => window.removeEventListener(SIGNED_OUT_EVENT, onSignedOut)
  }, [])

  useEffect(() => {
    authApi
      .me()
      .then(setUser)
      .catch(() => setUser(null))
      .finally(() => setLoading(false))
  }, [])

  async function login(username: string, password: string) {
    const res = await authApi.login(username, password)
    if (res.status === 'totp_required') return { challenge: res.challenge }
    setUser(await authApi.me())
    setExpired(false)
    return null
  }

  async function completeTwoFactor(challenge: string, factor: { code?: string; recovery_code?: string }) {
    await authApi.login2fa(challenge, factor)
    setUser(await authApi.me())
    setExpired(false)
  }

  async function logout() {
    try {
      await authApi.logout()
    } catch (err) {
      // 401: the session has already ended, which is what was asked for.
      if (!(err instanceof ApiError && err.status === 401)) throw err
    }
    setExpired(false)
    setUser(null)
  }

  async function refreshUser() {
    setUser(await authApi.me())
  }

  return <AuthContext.Provider value={{ user, loading, expired, login, completeTwoFactor, logout, refreshUser }}>{children}</AuthContext.Provider>
}

export function useAuth() {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error('useAuth must be used within AuthProvider')
  return ctx
}

export { ApiError }
