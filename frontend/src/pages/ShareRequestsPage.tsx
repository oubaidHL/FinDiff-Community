// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Copy } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import Modal from '@/components/ui/Modal'
import { shareRequestsApi, type Shareable, type ShareRequest } from '@/api/shareRequests'
import { copyText } from '@/lib/clipboard'
import { ApiError } from '@/api/client'
import { formatBytes } from '@/lib/dumpUtils'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from '@/components/dumps/ui'
import RequestStatusChip from '@/components/dumps/RequestStatus'

// For editors: ask an administrator to share a dump, and collect the link once approved.
export default function ShareRequestsPage() {
  const { t } = useTranslation()
  const [dumps, setDumps] = useState<Shareable[]>([])
  const [mine, setMine] = useState<ShareRequest[]>([])
  const [error, setError] = useState<string | null>(null)
  const [target, setTarget] = useState<Shareable | null>(null)
  const [reason, setReason] = useState('')
  const [ttl, setTtl] = useState(24)
  const [downloads, setDownloads] = useState(1)
  const [email, setEmail] = useState('')
  const [busy, setBusy] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  const [link, setLink] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)

  const load = useCallback(() => {
    shareRequestsApi.shareable().then(setDumps).catch(() => setError(t('requests.loadFailed')))
    shareRequestsApi.mine().then(setMine).catch(() => undefined)
  }, [t])
  useEffect(() => {
    load()
  }, [load])

  function open(d: Shareable) {
    setTarget(d)
    setReason('')
    setTtl(24)
    setDownloads(1)
    setEmail('')
    setFormError(null)
  }

  async function submit() {
    if (!target) return
    setBusy(true)
    setFormError(null)
    try {
      await shareRequestsApi.create({ job_id: target.job_id, reason, ttl_hours: ttl, max_downloads: downloads, recipient_email: email.trim() || undefined })
      setTarget(null)
      load()
    } catch (e) {
      setFormError(e instanceof ApiError ? e.message : t('requests.createFailed'))
    } finally {
      setBusy(false)
    }
  }

  async function reveal(r: ShareRequest) {
    setError(null)
    try {
      const { url } = await shareRequestsApi.revealLink(r.id)
      setCopied(false)
      setLink(url)
      load()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('requests.revealFailed'))
      load()
    }
  }

  return (
    <div>
      <PageHeader title={t('requests.title')} description={t('requests.description')} />
      <div className="space-y-6 px-4 py-4 md:px-8 md:py-6">
        <ErrorNote message={error} />

        <section aria-labelledby="avail-title" className="space-y-2">
          <h2 id="avail-title" className="text-sm font-semibold text-foreground">
            {t('requests.available')}
          </h2>
          {dumps.length === 0 ? (
            <p className="rounded-lg border border-dashed border-border px-4 py-6 text-center text-sm text-muted-foreground">{t('requests.noDumps')}</p>
          ) : (
            <div className="overflow-x-auto rounded-lg border border-border bg-card">
              <table className="w-full text-sm">
                <caption className="sr-only">{t('requests.available')}</caption>
                <thead>
                  <tr className="border-b border-border text-left text-xs text-muted-foreground">
                    <th scope="col" className="px-4 py-2 font-medium">{t('dumps.database')}</th>
                    <th scope="col" className="px-4 py-2 font-medium">{t('requests.contents')}</th>
                    <th scope="col" className="px-4 py-2 font-medium">{t('dumps.col.created')}</th>
                    <th scope="col" className="px-4 py-2 text-right font-medium">{t('dumps.col.actions')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {dumps.map((d) => (
                    <tr key={d.job_id}>
                      <td className="px-4 py-2">
                        <span className="font-medium text-foreground">{d.database_name || '—'}</span> <span className="text-xs text-muted-foreground">{d.engine_type}</span>
                      </td>
                      <td className="px-4 py-2 text-xs">{t('requests.contentsValue', { tables: d.tables, rows: d.rows.toLocaleString(), size: formatBytes(d.bytes) })}</td>
                      <td className="px-4 py-2 text-xs text-muted-foreground">{new Date(d.created_at).toLocaleString()}</td>
                      <td className="px-4 py-2 text-right">
                        <button className={btnPrimary} onClick={() => open(d)}>
                          {t('requests.request')}
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>

        <section aria-labelledby="mine-title" className="space-y-2">
          <h2 id="mine-title" className="text-sm font-semibold text-foreground">
            {t('requests.mine')}
          </h2>
          {mine.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t('requests.noneMine')}</p>
          ) : (
            <div className="overflow-x-auto rounded-lg border border-border bg-card">
              <table className="w-full text-sm">
                <caption className="sr-only">{t('requests.mine')}</caption>
                <thead>
                  <tr className="border-b border-border text-left text-xs text-muted-foreground">
                    <th scope="col" className="px-4 py-2 font-medium">{t('dumps.database')}</th>
                    <th scope="col" className="px-4 py-2 font-medium">{t('requests.reason')}</th>
                    <th scope="col" className="px-4 py-2 font-medium">{t('dumps.col.status')}</th>
                    <th scope="col" className="px-4 py-2 text-right font-medium">{t('dumps.col.actions')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {mine.map((r) => (
                    <tr key={r.id}>
                      <td className="px-4 py-2 font-medium text-foreground">{r.database_name || '—'}</td>
                      <td className="max-w-xs px-4 py-2 text-xs">{r.reason}</td>
                      <td className="px-4 py-2 text-xs">
                        <RequestStatusChip status={r.status} />
                        {r.decided_by && <span className="mt-1 block text-muted-foreground">{t('requests.by', { name: r.decided_by })}</span>}
                        {r.decision_note && <span className="block text-muted-foreground">“{r.decision_note}”</span>}
                        {r.status === 'approved' && r.recipient_email && <span className="block text-muted-foreground">{t('requests.emailedTo', { email: r.recipient_email })}</span>}
                      </td>
                      <td className="whitespace-nowrap px-4 py-2 text-right">
                        {r.status === 'pending' && (
                          <button className={btnSecondary} onClick={() => shareRequestsApi.cancel(r.id).then(load)}>
                            {t('requests.withdraw')}
                          </button>
                        )}
                        {r.status === 'approved' && r.link_available && (
                          <button className={btnPrimary} onClick={() => reveal(r)}>
                            {t('requests.showLink')}
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>

      <Modal
        open={!!target}
        onClose={() => setTarget(null)}
        title={t('requests.requestTitle')}
        width="max-w-lg"
        footer={
          <>
            <button onClick={() => setTarget(null)} className={btnSecondary}>
              {t('common.cancel')}
            </button>
            <button onClick={submit} disabled={busy || reason.trim() === ''} className={btnPrimary}>
              {busy ? t('common.saving') : t('requests.send')}
            </button>
          </>
        }
      >
        <div className="space-y-4">
          <p className="text-sm text-muted-foreground">{t('requests.requestIntro', { name: target?.database_name ?? '' })}</p>
          <Field label={t('requests.reasonLabel')} hint={t('requests.reasonHelp')}>
            {(id) => <textarea id={id} rows={3} maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} className={inputClass} />}
          </Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('requests.lifetimeHours')}>
              {(id) => <input id={id} type="number" min={1} max={168} value={ttl} onChange={(e) => setTtl(Number(e.target.value))} className={inputClass} />}
            </Field>
            <Field label={t('dumps.share.maxDownloads')}>
              {(id) => <input id={id} type="number" min={1} max={20} value={downloads} onChange={(e) => setDownloads(Number(e.target.value))} className={inputClass} />}
            </Field>
          </div>
          <Field label={t('dumps.share.recipient')} hint={t('requests.recipientHelp')}>
            {(id) => <input id={id} type="email" value={email} onChange={(e) => setEmail(e.target.value)} className={inputClass} />}
          </Field>
          <ErrorNote message={formError} />
        </div>
      </Modal>

      <Modal
        open={!!link}
        onClose={() => setLink(null)}
        title={t('requests.linkTitle')}
        footer={
          <button onClick={() => setLink(null)} className={btnSecondary}>
            {t('common.close')}
          </button>
        }
      >
        <div className="space-y-2">
          <div className="flex gap-2">
            <input readOnly aria-label={t('dumps.share.link')} value={link ?? ''} onFocus={(e) => e.currentTarget.select()} className={inputClass} />
            <button
              className={btnSecondary}
              aria-label={t('common.copy')}
              onClick={() => copyText(link ?? '').then(setCopied)}
            >
              <Copy size={14} />
            </button>
          </div>
          <p role="status" className="text-xs text-muted-foreground">
            {copied ? t('common.copied') : t('requests.linkOnce')}
          </p>
        </div>
      </Modal>
    </div>
  )
}
