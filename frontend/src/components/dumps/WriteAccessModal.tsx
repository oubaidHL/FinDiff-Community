// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import Modal from '@/components/ui/Modal'
import type { MonitoredDatabase } from '@/api/databases'
import { dumpsApi } from '@/api/dumps'
import { ApiError } from '@/api/client'
import { btnDanger, btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from './ui'

// Import writes to the database, so it uses its own connection string, separate
// from the (read-only) monitoring one. The string is tested before it is saved.
export default function WriteAccessModal({
  database,
  enabled,
  onClose,
  onChanged,
}: {
  database: MonitoredDatabase | null
  enabled: boolean
  onClose: () => void
  onChanged: () => void
}) {
  const { t } = useTranslation()
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState<'save' | 'disable' | null>(null)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    setValue('')
    setError(null)
    setBusy(null)
  }, [database])

  async function submit(conn: string, kind: 'save' | 'disable') {
    if (!database) return
    setBusy(kind)
    setError(null)
    try {
      await dumpsApi.setImportConnection(database.id, conn)
      onChanged()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.access.failed'))
    } finally {
      setBusy(null)
    }
  }

  return (
    <Modal
      open={!!database}
      onClose={onClose}
      title={t('dumps.access.modalTitle', { name: database?.name ?? '' })}
      width="max-w-lg"
      footer={
        <>
          {enabled && (
            <button onClick={() => submit('', 'disable')} disabled={busy !== null} className={`${btnDanger} mr-auto`}>
              {busy === 'disable' ? t('common.saving') : t('dumps.access.disable')}
            </button>
          )}
          <button onClick={onClose} className={btnSecondary}>
            {t('common.cancel')}
          </button>
          <button onClick={() => submit(value, 'save')} disabled={!value.trim() || busy !== null} className={btnPrimary}>
            {busy === 'save' ? t('dumps.access.testing') : t('dumps.access.saveTest')}
          </button>
        </>
      }
    >
      <div className="space-y-4">
        <p className="text-sm text-muted-foreground">{t('dumps.access.explain')}</p>
        <Field label={t('dumps.access.connectionString')} hint={t('dumps.access.secretHint')}>
          {(id) => <input id={id} type="password" autoComplete="off" value={value} onChange={(e) => setValue(e.target.value)} className={inputClass} placeholder={enabled ? t('dumps.access.keepPlaceholder') : ''} />}
        </Field>
        <ErrorNote message={error} />
      </div>
    </Modal>
  )
}
