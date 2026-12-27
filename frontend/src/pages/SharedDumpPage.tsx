// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Download, Mail } from 'lucide-react'
import { dumpsApi, type ShareInfo } from '@/api/dumps'
import { ApiError } from '@/api/client'
import LanguageSwitcher from '@/components/layout/LanguageSwitcher'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from '@/components/dumps/ui'

// Public page for a dump share link. No account needed: the link is the
// credential, and (when the sender named a recipient) a code mailed to that
// address is also required.
export default function SharedDumpPage() {
  const { token = '' } = useParams()
  const { t } = useTranslation()
  const [info, setInfo] = useState<ShareInfo | null>(null)
  const [gone, setGone] = useState(false)
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState<'code' | 'download' | null>(null)
  const [message, setMessage] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [started, setStarted] = useState(false)

  useEffect(() => {
    dumpsApi
      .sharedInfo(token)
      .then(setInfo)
      .catch(() => setGone(true))
  }, [token])

  async function sendCode() {
    setBusy('code')
    setError(null)
    setMessage(null)
    try {
      await dumpsApi.sharedRequestCode(token)
      setMessage(t('shared.codeSent'))
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('shared.codeFailed'))
    } finally {
      setBusy(null)
    }
  }

  async function download() {
    setBusy('download')
    setError(null)
    setMessage(null)
    try {
      const { url } = await dumpsApi.sharedAuthorize(token, code.trim())
      setStarted(true)
      window.location.assign(url) // a native browser download: nothing is held in memory
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('shared.downloadFailed'))
    } finally {
      setBusy(null)
    }
  }

  return (
    <main id="main-content" className="mx-auto flex min-h-screen max-w-md flex-col justify-center gap-6 px-4 py-10">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2">
          <div className="flex items-center gap-1" aria-hidden="true">
            <span className="h-2 w-2 rounded-full bg-diff-insert" />
            <span className="h-2 w-2 rounded-full bg-diff-update" />
            <span className="h-2 w-2 rounded-full bg-diff-delete" />
          </div>
          <span className="text-sm font-semibold tracking-tight">FinDiff</span>
        </div>
        <LanguageSwitcher />
      </div>

      <div className="space-y-4 rounded-lg border border-border bg-card p-6">
        <h1 className="text-lg font-semibold tracking-tight text-foreground">{t('shared.title')}</h1>

        {gone ? (
          <p role="alert" className="text-sm text-muted-foreground">
            {t('shared.unavailable')}
          </p>
        ) : !info ? (
          <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
        ) : (
          <>
            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
              <dt className="text-muted-foreground">{t('shared.database')}</dt>
              <dd className="font-medium text-foreground">
                {info.database_name} ({info.engine_type})
              </dd>
              <dt className="text-muted-foreground">{t('shared.contents')}</dt>
              <dd>{t('shared.contentsValue', { tables: info.tables, rows: info.rows.toLocaleString() })}</dd>
              <dt className="text-muted-foreground">{t('shared.expires')}</dt>
              <dd>{new Date(info.expires_at).toLocaleString()}</dd>
              <dt className="text-muted-foreground">{t('shared.left')}</dt>
              <dd>{info.downloads_left}</dd>
            </dl>

            {info.needs_code && (
              <div className="space-y-3 border-t border-border pt-4">
                <p className="text-sm text-muted-foreground">{t('shared.needsCode')}</p>
                <button onClick={sendCode} disabled={busy !== null} className={btnSecondary}>
                  <span className="inline-flex items-center gap-1.5">
                    <Mail size={14} aria-hidden="true" />
                    {busy === 'code' ? t('shared.sending') : t('shared.sendCode')}
                  </span>
                </button>
                <Field label={t('shared.codeLabel')}>
                  {(id) => <input id={id} inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, ''))} className={inputClass} />}
                </Field>
              </div>
            )}

            <button onClick={download} disabled={busy !== null || (info.needs_code && code.length !== 6) || started} className={`${btnPrimary} w-full`}>
              <span className="inline-flex items-center justify-center gap-1.5">
                <Download size={14} aria-hidden="true" />
                {busy === 'download' ? t('shared.preparing') : started ? t('shared.started') : t('shared.download')}
              </span>
            </button>
            {message && (
              <p role="status" className="text-sm text-diff-insert">
                {message}
              </p>
            )}
            <ErrorNote message={error} />
            <p className="text-xs text-muted-foreground">{t('shared.footer')}</p>
          </>
        )}
      </div>
    </main>
  )
}
