// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { authApi } from '@/api/auth'
import { ApiError } from '@/api/client'
import { cn } from '@/lib/utils'

export default function ChangePasswordForm({ onSuccess, submitLabel }: { onSuccess: () => void; submitLabel?: string }) {
  const { t } = useTranslation()
  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    setError(null)

    if (newPassword.length < 8) {
      setError(t('changePassword.tooShort'))
      return
    }
    if (newPassword !== confirmPassword) {
      setError(t('changePassword.mismatch'))
      return
    }

    setSubmitting(true)
    try {
      await authApi.changePassword(currentPassword, newPassword)
      onSuccess()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('changePassword.genericError'))
    } finally {
      setSubmitting(false)
    }
  }

  const inputClass = 'w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground outline-none ring-primary/40 focus:ring-2'

  return (
    <form onSubmit={handleSubmit} className="space-y-4">
      <div>
        <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('changePassword.currentPassword')}</label>
        <input aria-label={t('changePassword.currentPassword')} type="password" required value={currentPassword} onChange={(e) => setCurrentPassword(e.target.value)} className={inputClass} />
      </div>
      <div>
        <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('changePassword.newPassword')}</label>
        <input aria-label={t('changePassword.newPassword')} type="password" required value={newPassword} onChange={(e) => setNewPassword(e.target.value)} className={inputClass} />
      </div>
      <div>
        <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('changePassword.confirmPassword')}</label>
        <input aria-label={t('changePassword.confirmPassword')} type="password" required value={confirmPassword} onChange={(e) => setConfirmPassword(e.target.value)} className={inputClass} />
      </div>

      {error && <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{error}</p>}

      <button
        type="submit"
        disabled={submitting}
        className={cn(
          'w-full rounded-md bg-primary px-3 py-2 text-sm font-medium text-primary-foreground transition-opacity',
          submitting ? 'opacity-60' : 'hover:opacity-90',
        )}
      >
        {submitting ? t('common.saving') : submitLabel ?? t('changePassword.submit')}
      </button>
    </form>
  )
}
