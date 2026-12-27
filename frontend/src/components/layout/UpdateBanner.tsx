// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Sparkles, X } from 'lucide-react'
import type { VersionStatus } from '@/api/version'
import { dismiss, isDismissed } from '@/hooks/useVersion'

// Shown to administrators (the people who can update) until they dismiss this particular release.
export default function UpdateBanner({ status }: { status: VersionStatus }) {
  const { t } = useTranslation()
  const [hidden, setHidden] = useState(() => isDismissed(status.latest))
  if (hidden || !status.update_available) return null
  return (
    <div role="status" className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-primary/30 bg-primary/10 px-4 py-2 text-sm md:px-8">
      <Sparkles size={15} className="shrink-0 text-primary" aria-hidden="true" />
      <span className="min-w-0 flex-1 text-foreground">
        <strong className="font-semibold">{t('update.banner', { latest: status.latest })}</strong>{' '}
        <span className="text-muted-foreground">{t('update.running', { current: status.current })}</span>
      </span>
      <Link to="/about#update" className="font-medium text-primary hover:underline">
        {t('update.howTo')}
      </Link>
      {status.url && (
        <a href={status.url} target="_blank" rel="noopener noreferrer" className="font-medium text-primary hover:underline">
          {t('update.whatsNew')}
        </a>
      )}
      <button
        onClick={() => {
          dismiss(status.latest)
          setHidden(true)
        }}
        aria-label={t('update.dismiss')}
        className="rounded p-1 text-muted-foreground hover:bg-primary/10 hover:text-foreground"
      >
        <X size={14} />
      </button>
    </div>
  )
}
