// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import Modal from '@/components/ui/Modal'
import { shareRequestsApi, type ShareRequest } from '@/api/shareRequests'
import { ApiError } from '@/api/client'
import { btnDanger, btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from './ui'
import RequestStatusChip from './RequestStatus'

// Administrator view: decide pending requests, and see what was decided.
export default function RequestsTab({ onChanged }: { onChanged?: (pending: number) => void }) {
  const { t } = useTranslation()
  const [list, setList] = useState<ShareRequest[]>([])
  const [error, setError] = useState<string | null>(null)
  const [deciding, setDeciding] = useState<{ req: ShareRequest; mode: 'approve' | 'reject' } | null>(null)
  const [note, setNote] = useState('')
  const [ttl, setTtl] = useState(24)
  const [downloads, setDownloads] = useState(1)
  const [busy, setBusy] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)

  const load = useCallback(() => {
    shareRequestsApi
      .list()
      .then((l) => {
        setList(l)
        onChanged?.(l.filter((r) => r.status === 'pending').length)
      })
      .catch(() => setError(t('requests.loadFailed')))
  }, [onChanged, t])
  useEffect(() => {
    load()
  }, [load])

  function open(req: ShareRequest, mode: 'approve' | 'reject') {
    setDeciding({ req, mode })
    setNote('')
    setTtl(req.ttl_hours)
    setDownloads(req.max_downloads)
    setFormError(null)
  }

  async function decide() {
    if (!deciding) return
    setBusy(true)
    setFormError(null)
    try {
      if (deciding.mode === 'approve') {
        await shareRequestsApi.approve(deciding.req.id, { note, ttl_hours: ttl, max_downloads: downloads })
      } else {
        await shareRequestsApi.reject(deciding.req.id, note)
      }
      setDeciding(null)
      load()
    } catch (e) {
      setFormError(e instanceof ApiError ? e.message : t('requests.decideFailed'))
    } finally {
      setBusy(false)
    }
  }

  const pending = list.filter((r) => r.status === 'pending')
  const decided = list.filter((r) => r.status !== 'pending')

  const Table = ({ rows, actions }: { rows: ShareRequest[]; actions: boolean }) => (
    <div className="overflow-x-auto rounded-lg border border-border bg-card">
      <table className="w-full text-sm">
        <caption className="sr-only">{actions ? t('requests.pendingTitle') : t('requests.decidedTitle')}</caption>
        <thead>
          <tr className="border-b border-border text-left text-xs text-muted-foreground">
            <th scope="col" className="px-4 py-2 font-medium">{t('requests.requester')}</th>
            <th scope="col" className="px-4 py-2 font-medium">{t('dumps.database')}</th>
            <th scope="col" className="px-4 py-2 font-medium">{t('requests.reason')}</th>
            <th scope="col" className="px-4 py-2 font-medium">{t('requests.terms')}</th>
            <th scope="col" className="px-4 py-2 font-medium">{actions ? t('dumps.col.created') : t('requests.decision')}</th>
            {actions && <th scope="col" className="px-4 py-2 text-right font-medium">{t('dumps.col.actions')}</th>}
          </tr>
        </thead>
        <tbody className="divide-y divide-border">
          {rows.map((r) => (
            <tr key={r.id}>
              <td className="px-4 py-2 font-medium text-foreground">{r.requested_by}</td>
              <td className="px-4 py-2">{r.database_name || '—'}</td>
              <td className="max-w-xs px-4 py-2 text-xs">{r.reason}</td>
              <td className="px-4 py-2 text-xs">
                {t('requests.termsValue', { hours: r.ttl_hours, count: r.max_downloads })}
                {r.recipient_email && <span className="block text-muted-foreground">→ {r.recipient_email}</span>}
              </td>
              <td className="px-4 py-2 text-xs text-muted-foreground">
                {actions ? (
                  new Date(r.created_at).toLocaleString()
                ) : (
                  <>
                    <RequestStatusChip status={r.status} />
                    <span className="mt-1 block">{r.decided_by && t('requests.by', { name: r.decided_by })}</span>
                    {r.decision_note && <span className="block">“{r.decision_note}”</span>}
                  </>
                )}
              </td>
              {actions && (
                <td className="whitespace-nowrap px-4 py-2 text-right">
                  <button className={btnPrimary} onClick={() => open(r, 'approve')}>
                    {t('requests.approve')}
                  </button>{' '}
                  <button className={btnSecondary} onClick={() => open(r, 'reject')}>
                    {t('requests.reject')}
                  </button>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )

  return (
    <div role="tabpanel" id="panel-requests" aria-labelledby="tab-requests" className="space-y-4">
      <p className="max-w-3xl text-sm text-muted-foreground">{t('requests.adminIntro')}</p>
      <ErrorNote message={error} />
      <h2 className="text-sm font-semibold text-foreground">{t('requests.pendingTitle')}</h2>
      {pending.length === 0 ? <p className="rounded-lg border border-dashed border-border px-4 py-6 text-center text-sm text-muted-foreground">{t('requests.nonePending')}</p> : <Table rows={pending} actions />}
      {decided.length > 0 && (
        <>
          <h2 className="text-sm font-semibold text-foreground">{t('requests.decidedTitle')}</h2>
          <Table rows={decided} actions={false} />
        </>
      )}

      <Modal
        open={!!deciding}
        onClose={() => setDeciding(null)}
        title={deciding?.mode === 'approve' ? t('requests.approveTitle') : t('requests.rejectTitle')}
        width="max-w-lg"
        footer={
          <>
            <button onClick={() => setDeciding(null)} className={btnSecondary}>
              {t('common.cancel')}
            </button>
            <button onClick={decide} disabled={busy} className={deciding?.mode === 'reject' ? btnDanger : btnPrimary}>
              {busy ? t('common.saving') : deciding?.mode === 'approve' ? t('requests.approve') : t('requests.reject')}
            </button>
          </>
        }
      >
        {deciding && (
          <div className="space-y-4">
            <p className="text-sm">
              <span className="font-medium">{deciding.req.requested_by}</span> — {deciding.req.database_name}
            </p>
            <blockquote className="rounded-md bg-muted px-3 py-2 text-sm">{deciding.req.reason}</blockquote>
            {deciding.mode === 'approve' && (
              <>
                <p className="text-xs text-muted-foreground">{t('requests.tightenHelp')}</p>
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t('requests.lifetimeHours')}>
                    {(id) => <input id={id} type="number" min={1} max={deciding.req.ttl_hours} value={ttl} onChange={(e) => setTtl(Number(e.target.value))} className={inputClass} />}
                  </Field>
                  <Field label={t('dumps.share.maxDownloads')}>
                    {(id) => <input id={id} type="number" min={1} max={deciding.req.max_downloads} value={downloads} onChange={(e) => setDownloads(Number(e.target.value))} className={inputClass} />}
                  </Field>
                </div>
                <p className="text-xs text-muted-foreground">{deciding.req.recipient_email ? t('requests.willEmail', { email: deciding.req.recipient_email }) : t('requests.requesterGetsLink')}</p>
              </>
            )}
            <Field label={t('requests.note')}>{(id) => <textarea id={id} rows={2} value={note} onChange={(e) => setNote(e.target.value)} className={inputClass} />}</Field>
            <ErrorNote message={formError} />
          </div>
        )}
      </Modal>
    </div>
  )
}
