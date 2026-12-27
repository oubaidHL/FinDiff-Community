// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import Modal from '@/components/ui/Modal'
import type { DumpJob } from '@/api/dumps'
import { destinationsApi, type Destination } from '@/api/destinations'
import { ApiError } from '@/api/client'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from './ui'

// Copies a finished dump to a saved destination, as its own job so the result is visible.
export default function SendModal({ job, onClose, onStarted }: { job: DumpJob | null; onClose: () => void; onStarted: (jobId: string) => void }) {
  const { t } = useTranslation()
  const [list, setList] = useState<Destination[] | null>(null)
  const [dest, setDest] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!job) return
    setDest('')
    setError(null)
    destinationsApi.list().then(setList).catch(() => setError(t('dumps.storage.loadFailed')))
  }, [job, t])

  async function send() {
    if (!job) return
    setBusy(true)
    setError(null)
    try {
      const r = await destinationsApi.send(job.id, dest)
      onStarted(r.job_id)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.storage.sendFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open={job !== null}
      onClose={onClose}
      title={t('dumps.storage.sendTitle')}
      footer={
        <>
          <button className={btnSecondary} onClick={onClose}>
            {t('common.cancel')}
          </button>
          <button className={btnPrimary} disabled={!dest || busy} onClick={send}>
            {busy ? t('dumps.storage.sending') : t('dumps.storage.send')}
          </button>
        </>
      }
    >
      <div className="space-y-3">
        <p className="text-sm text-muted-foreground">{t('dumps.storage.sendIntro')}</p>
        {list && list.length === 0 ? (
          <p className="text-sm">{t('dumps.storage.noneYet')}</p>
        ) : (
          <Field label={t('dumps.storage.destination')}>
            {(id) => (
              <select id={id} value={dest} onChange={(e) => setDest(e.target.value)} className={inputClass}>
                <option value="" disabled>
                  {t('dumps.storage.choose')}
                </option>
                {(list ?? []).map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.name} ({t(`dumps.storage.kinds.${d.kind}`)})
                  </option>
                ))}
              </select>
            )}
          </Field>
        )}
        <ErrorNote message={error} />
      </div>
    </Modal>
  )
}
