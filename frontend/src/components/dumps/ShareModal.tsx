// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Copy } from 'lucide-react'
import Modal from '@/components/ui/Modal'
import { dumpsApi, type DumpJob, type DumpShare, type ShareCreated } from '@/api/dumps'
import { copyText } from '@/lib/clipboard'
import { ApiError } from '@/api/client'
import { shareState } from '@/lib/dumpUtils'
import { useLatest } from '@/hooks/useLatest'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from './ui'

export default function ShareModal({ job, onClose }: { job: DumpJob | null; onClose: () => void }) {
  const { t } = useTranslation()
  const [ttl, setTtl] = useState(24)
  const [maxDownloads, setMaxDownloads] = useState(1)
  const [email, setEmail] = useState('')
  const [created, setCreated] = useState<ShareCreated | null>(null)
  const [shares, setShares] = useState<DumpShare[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)

  const begin = useLatest()
  const load = useCallback(
    (id: string) => {
      const isLatest = begin()
      return dumpsApi.listShares(id).then((s) => isLatest() && setShares(s)).catch(() => isLatest() && setShares([]))
    },
    [begin],
  )

  useEffect(() => {
    if (job) {
      setTtl(24)
      setMaxDownloads(1)
      setEmail('')
      setCreated(null)
      setError(null)
      setCopied(false)
      setShares([])
      load(job.id)
    }
  }, [job, load])

  async function create() {
    if (!job) return
    setBusy(true)
    setError(null)
    try {
      const c = await dumpsApi.createShare(job.id, { ttl_hours: ttl, max_downloads: maxDownloads, recipient_email: email.trim() || undefined })
      setCreated(c)
      load(job.id)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.share.failed'))
    } finally {
      setBusy(false)
    }
  }

  async function revoke(id: string) {
    await dumpsApi.revokeShare(id).catch(() => undefined)
    if (job) load(job.id)
  }

  async function copy() {
    if (!created) return
    setCopied(await copyText(created.url)) // on failure the link stays selectable in the field below
  }

  return (
    <Modal
      open={!!job}
      onClose={onClose}
      title={t('dumps.share.title')}
      width="max-w-lg"
      footer={
        <>
          <button onClick={onClose} className={btnSecondary}>
            {t('common.close')}
          </button>
          {!created && (
            <button onClick={create} disabled={busy} className={btnPrimary}>
              {busy ? t('dumps.share.creating') : t('dumps.share.create')}
            </button>
          )}
        </>
      }
    >
      <div className="space-y-4">
        <p className="text-sm text-muted-foreground">{t('dumps.share.intro')}</p>

        {created ? (
          <div className="space-y-2 rounded-md border border-border p-3">
            <p className="text-sm font-medium text-foreground">{t('dumps.share.created')}</p>
            <div className="flex gap-2">
              <input readOnly aria-label={t('dumps.share.link')} value={created.url} onFocus={(e) => e.currentTarget.select()} className={inputClass} />
              <button onClick={copy} className={btnSecondary} aria-label={t('common.copy')}>
                <Copy size={14} />
              </button>
            </div>
            <p role="status" className="text-xs text-muted-foreground">
              {copied ? t('common.copied') : t('dumps.share.onlyOnce')}
              {created.mailed && ` ${t('dumps.share.mailed', { email: created.share.recipient_email })}`}
            </p>
          </div>
        ) : (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('dumps.share.ttl')}>
              {(id) => (
                <select id={id} value={ttl} onChange={(e) => setTtl(Number(e.target.value))} className={inputClass}>
                  <option value={1}>{t('dumps.share.ttl1h')}</option>
                  <option value={24}>{t('dumps.share.ttl24h')}</option>
                  <option value={72}>{t('dumps.share.ttl3d')}</option>
                  <option value={168}>{t('dumps.share.ttl7d')}</option>
                </select>
              )}
            </Field>
            <Field label={t('dumps.share.maxDownloads')}>
              {(id) => <input id={id} type="number" min={1} max={20} value={maxDownloads} onChange={(e) => setMaxDownloads(Number(e.target.value))} className={inputClass} />}
            </Field>
            <div className="sm:col-span-2">
              <Field label={t('dumps.share.recipient')} hint={t('dumps.share.recipientHelp')}>
                {(id) => <input id={id} type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="name@example.com" className={inputClass} />}
              </Field>
            </div>
          </div>
        )}
        <ErrorNote message={error} />

        {shares.length > 0 && (
          <div>
            <h3 className="mb-1.5 text-xs font-medium text-muted-foreground">{t('dumps.share.existing')}</h3>
            <ul className="divide-y divide-border rounded-md border border-border text-sm">
              {shares.map((s) => {
                const st = shareState(s)
                return (
                  <li key={s.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                    <span className="font-medium">{t(`dumps.share.state.${st}`)}</span>
                    <span className="text-xs text-muted-foreground">
                      {t('dumps.share.usage', { used: s.downloads, max: s.max_downloads })} · {t('dumps.share.expires', { when: new Date(s.expires_at).toLocaleString() })}
                      {s.recipient_email && ` · ${s.recipient_email}`}
                    </span>
                    {st === 'active' && (
                      <button className="ml-auto text-xs font-medium text-diff-delete underline" onClick={() => revoke(s.id)}>
                        {t('dumps.share.revoke')}
                      </button>
                    )}
                  </li>
                )
              })}
            </ul>
          </div>
        )}
      </div>
    </Modal>
  )
}
