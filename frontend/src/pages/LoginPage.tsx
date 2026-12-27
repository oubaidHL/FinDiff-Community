// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useAuth, ApiError } from '@/hooks/useAuth'
import { cn } from '@/lib/utils'
import LanguageSwitcher from '@/components/layout/LanguageSwitcher'
import ThemeSwitcher from '@/components/layout/ThemeSwitcher'
import { knownSSOError, ssoApi } from '@/api/sso'

export default function LoginPage() {
  const { t } = useTranslation()
  const { login, completeTwoFactor, expired } = useAuth()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [challenge, setChallenge] = useState<string | null>(null)
  const [factor, setFactor] = useState('')
  const [useRecovery, setUseRecovery] = useState(false)
  const [sso, setSso] = useState<{ enabled: boolean; label?: string } | null>(null)
  const [params] = useSearchParams()
  const ssoError = knownSSOError(params.get('sso_error'))

  useEffect(() => {
    ssoApi.publicConfig().then(setSso).catch(() => setSso({ enabled: false }))
  }, [])

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    setError(null)
    setSubmitting(true)
    try {
      if (challenge) {
        await completeTwoFactor(challenge, useRecovery ? { recovery_code: factor } : { code: factor })
        return // LoginRoute moves on as soon as the user is known
      }
      const pending = await login(username, password)
      if (pending) {
        setChallenge(pending.challenge)
        setPassword('') // the password has done its job; don't keep it in memory/DOM
        return
      }
    } catch (err) {
      if (challenge && err instanceof ApiError && err.body?.restart === true) {
        // The sign-in attempt was destroyed (expired or too many wrong codes).
        backToPassword()
      }
      setError(err instanceof ApiError ? err.message : t('login.genericError'))
      setFactor('')
    } finally {
      setSubmitting(false)
    }
  }

  function backToPassword() {
    setChallenge(null)
    setFactor('')
    setUseRecovery(false)
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-background px-4">
      <div className="w-full max-w-sm">
        <div className="mb-8 flex flex-col items-center gap-3">
          <div className="flex items-center gap-1.5" aria-hidden="true">
            <span className="h-2.5 w-2.5 rounded-full bg-diff-insert" />
            <span className="h-2.5 w-2.5 rounded-full bg-diff-update" />
            <span className="h-2.5 w-2.5 rounded-full bg-diff-delete" />
          </div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">FinDiff</h1>
          <p className="text-sm text-muted-foreground">{t('login.tagline')}</p>
        </div>

        <form
          onSubmit={handleSubmit}
          className="rounded-md border border-border bg-card p-6 shadow-sm"
        >
          {challenge ? (
            <div className="mb-5">
              <p className="mb-3 text-sm text-muted-foreground">{useRecovery ? t('login.twoFactor.recoveryHint') : t('login.twoFactor.codeHint')}</p>
              <label htmlFor="factor" className="mb-1.5 block text-sm font-medium text-foreground">
                {useRecovery ? t('login.twoFactor.recoveryLabel') : t('login.twoFactor.codeLabel')}
              </label>
              <input
                id="factor"
                autoFocus
                autoComplete="one-time-code"
                inputMode={useRecovery ? 'text' : 'numeric'}
                value={factor}
                onChange={(e) => setFactor(e.target.value)}
                required
                className="w-full rounded-md border border-border bg-background px-3 py-2 text-center font-mono text-lg tracking-widest text-foreground outline-none ring-primary/40 focus:ring-2"
              />
              <div className="mt-3 flex items-center justify-between text-xs">
                <button type="button" onClick={() => { setUseRecovery((v) => !v); setFactor('') }} className="text-primary hover:underline">
                  {useRecovery ? t('login.twoFactor.useApp') : t('login.twoFactor.useRecovery')}
                </button>
                <button type="button" onClick={backToPassword} className="text-muted-foreground hover:text-foreground">
                  {t('login.twoFactor.back')}
                </button>
              </div>
            </div>
          ) : (
            <>
          <div className="mb-4">
            <label htmlFor="username" className="mb-1.5 block text-sm font-medium text-foreground">
              {t('login.username')}
            </label>
            <input
              id="username"
              autoFocus
              autoCapitalize="none"
              spellCheck={false}
              autoComplete="username"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              required
              className="w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground outline-none ring-primary/40 focus:ring-2"
            />
          </div>

          <div className="mb-5">
            <label htmlFor="password" className="mb-1.5 block text-sm font-medium text-foreground">
              {t('login.password')}
            </label>
            <input
              id="password"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              required
              className="w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground outline-none ring-primary/40 focus:ring-2"
            />
          </div>

            </>
          )}

          {expired && !error && !ssoError && !challenge && (
            <p role="status" className="mb-4 rounded-md bg-diff-update-bg px-3 py-2 text-sm text-diff-update">
              {t('login.sessionEnded')}
            </p>
          )}
          {(error || ssoError) && (
            <p role="alert" className="mb-4 rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">
              {error ?? t(`login.sso.error.${ssoError}`)}
            </p>
          )}

          <button
            type="submit"
            disabled={submitting}
            className={cn(
              'w-full rounded-md bg-primary px-3 py-2 text-sm font-medium text-primary-foreground transition-opacity',
              submitting ? 'opacity-60' : 'hover:opacity-90',
            )}
          >
            {submitting ? t('login.signingIn') : t('login.signIn')}
          </button>
        </form>

        {sso?.enabled && !challenge && (
          <div className="mt-4">
            <div className="mb-3 flex items-center gap-3 text-xs text-muted-foreground" aria-hidden="true">
              <span className="h-px flex-1 bg-border" />
              {t('login.sso.or')}
              <span className="h-px flex-1 bg-border" />
            </div>
            {/* A full page navigation: the provider answers with a redirect, not JSON. */}
            <a
              href={ssoApi.loginUrl}
              className="block w-full rounded-md border border-border px-3 py-2 text-center text-sm font-medium text-foreground hover:bg-muted"
            >
              {t('login.sso.signInWith', { name: sso.label || t('login.sso.default') })}
            </a>
          </div>
        )}

        <div className="mt-6 flex flex-col items-center gap-3">
          <div className="flex items-center gap-2">
            <LanguageSwitcher />
            <ThemeSwitcher />
          </div>
          <p className="text-center text-xs text-muted-foreground">{t('login.footer')}</p>
        </div>
      </div>
    </main>
  )
}
