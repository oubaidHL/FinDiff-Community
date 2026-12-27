// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { CheckCircle2, ClipboardCopy, RefreshCw, ScrollText, Sparkles, WifiOff } from 'lucide-react'
import { useAuth } from '@/hooks/useAuth'
import { useVersion } from '@/hooks/useVersion'
import { copyText } from '@/lib/clipboard'
import { debugInfo } from '@/lib/debugInfo'
import { releaseUrl } from '@/lib/project'
import { hasRole } from '@/lib/roles'
import { cn } from '@/lib/utils'

const pill = 'inline-flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted'

// What is running, whether a newer release exists, and how to move to it.
export default function VersionCard() {
  const { t, i18n } = useTranslation()
  const { user } = useAuth()
  const { status, checkNow } = useVersion()
  const [checking, setChecking] = useState(false)
  const [copied, setCopied] = useState<boolean | null>(null)
  const { hash } = useLocation()

  useEffect(() => {
    if (status && hash === '#update') document.getElementById('update')?.scrollIntoView({ block: 'start' })
  }, [status, hash])

  if (!status) return null
  const dev = status.current === 'dev'
  const when = status.checked_at ? new Date(status.checked_at).toLocaleString(i18n.language) : null

  async function check() {
    setChecking(true)
    try {
      await checkNow()
    } finally {
      setChecking(false)
    }
  }

  return (
    <section id="update" aria-labelledby="version-heading" className={cn('mb-8 rounded-md border bg-card p-5', status.update_available ? 'border-primary/50' : 'border-border')}>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 id="version-heading" className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
            {t('update.heading')}
          </h2>
          <p className="text-2xl font-semibold tabular-nums text-foreground">{dev ? t('update.devBuild') : `v${status.current}`}</p>
          {status.build && (
            <p className="mt-0.5 text-xs text-muted-foreground">
              {[status.build.commit, status.build.platform, status.build.go].filter(Boolean).join(' · ')}
            </p>
          )}
        </div>
        {hasRole(user, 'admin') && status.enabled && (
          <button onClick={check} disabled={checking} className="inline-flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium hover:bg-muted disabled:opacity-60">
            <RefreshCw size={14} className={cn(checking && 'animate-spin')} aria-hidden="true" />
            {t('update.checkNow')}
          </button>
        )}
      </div>

      {!status.enabled ? (
        <p className="mt-3 flex items-center gap-2 text-sm text-muted-foreground">
          <WifiOff size={15} aria-hidden="true" />
          {t('update.disabled')}
        </p>
      ) : status.update_available ? (
        <div className="mt-4 space-y-3">
          <p className="flex items-center gap-2 text-sm font-medium text-primary">
            <Sparkles size={15} aria-hidden="true" />
            {t('update.available', { latest: status.latest })}
            {status.released && <span className="font-normal text-muted-foreground">· {status.released}</span>}
          </p>
          {status.notes && <p className="text-sm text-foreground">{status.notes}</p>}
          <div>
            <p className="mb-1 text-xs font-medium text-muted-foreground">{t('update.howToTitle')}</p>
            <pre className="overflow-x-auto rounded-md bg-muted px-3 py-2 text-xs">{'docker compose pull\ndocker compose up -d'}</pre>
            <p className="mt-1 text-xs text-muted-foreground">{t('update.howToHelp')}</p>
          </div>
          {status.url && (
            <a href={status.url} target="_blank" rel="noopener noreferrer" className="inline-block text-sm font-medium text-primary hover:underline">
              {t('update.whatsNew')}
            </a>
          )}
        </div>
      ) : (
        !dev && (
          <p className="mt-3 flex items-center gap-2 text-sm text-diff-insert">
            <CheckCircle2 size={15} aria-hidden="true" />
            {status.checked_at && !status.error ? t('update.upToDate') : t('update.notChecked')}
          </p>
        )
      )}

      {status.enabled && (
        <p className="mt-3 text-xs text-muted-foreground">
          {when ? t('update.checkedAt', { when }) : t('update.neverChecked')}
          {status.error && <span className="text-diff-delete"> · {status.error}</span>}
        </p>
      )}
      <p className="mt-1 text-xs text-muted-foreground">{t('update.privacy')}</p>

      <div className="mt-4 flex flex-wrap gap-2 border-t border-border pt-4">
        <a href={releaseUrl(status.current)} target="_blank" rel="noopener noreferrer" className={pill}>
          <ScrollText size={14} aria-hidden="true" /> {t('about.releaseNotesLabel')}
        </a>
        <button onClick={() => copyText(debugInfo(status, i18n.language)).then(setCopied)} className={pill}>
          <ClipboardCopy size={14} aria-hidden="true" /> {t('about.copyDebugLabel')}
        </button>
      </div>
      <p role="status" className="mt-2 text-xs text-muted-foreground">
        {copied === null ? t('about.copyDebugHelp') : copied ? t('about.copyDebugDone') : t('about.copyDebugFailed')}
      </p>
    </section>
  )
}
