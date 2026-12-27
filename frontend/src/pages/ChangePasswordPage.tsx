// SPDX-License-Identifier: AGPL-3.0-only

import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { useAuth } from '@/hooks/useAuth'
import ChangePasswordForm from '@/components/auth/ChangePasswordForm'

// Full-page, no AppShell nav — reached either because must_change_password
// forces it (a temporary password from an invite must be replaced before
// anything else is usable) or by direct navigation for a voluntary change
// outside Settings. The forced case is a UX nudge, not a security
// boundary: every other API route still works for an authenticated
// session regardless of this flag.
export default function ChangePasswordPage() {
  const { t } = useTranslation()
  const { user, refreshUser, logout } = useAuth()
  const navigate = useNavigate()

  async function handleSuccess() {
    await refreshUser()
    navigate('/', { replace: true })
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-background px-4">
      <div className="w-full max-w-sm">
        <div className="mb-8 flex flex-col items-center gap-3">
          <div className="flex items-center gap-1.5" aria-hidden="true">
            <span className="h-2.5 w-2.5 rounded-full bg-diff-insert" />
            <span className="h-2.5 w-2.5 rounded-full bg-diff-update" />
            <span className="h-2.5 w-2.5 rounded-full bg-diff-delete" />
          </div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">{t('changePassword.title')}</h1>
          <p className="text-center text-sm text-muted-foreground">
            {user?.must_change_password ? t('changePassword.forcedHint') : t('changePassword.voluntaryHint')}
          </p>
        </div>

        <div className="rounded-md border border-border bg-card p-6 shadow-sm">
          <ChangePasswordForm onSuccess={handleSuccess} />
        </div>

        <button onClick={() => logout()} className="mt-4 w-full text-center text-xs text-muted-foreground hover:text-foreground">
          {t('nav.signOut')}
        </button>
      </div>
    </div>
  )
}
