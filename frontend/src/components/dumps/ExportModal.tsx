// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import Modal from '@/components/ui/Modal'
import type { MonitoredDatabase, TableMetadata } from '@/api/databases'
import { databasesApi } from '@/api/databases'
import { dumpsApi } from '@/api/dumps'
import { ApiError } from '@/api/client'
import AnonymizePanel from './AnonymizePanel'
import DestinationPicker from './DestinationPicker'
import { anonReady, cleanAnon, type AnonymizeOptions } from '@/api/anonymize'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from './ui'

const qualified = (t: TableMetadata) => (t.SchemaName ? `${t.SchemaName}.${t.TableName}` : t.TableName)

export default function ExportModal({
  open,
  databases,
  initialDatabaseId,
  onClose,
  onStarted,
}: {
  open: boolean
  databases: MonitoredDatabase[]
  initialDatabaseId?: string
  onClose: () => void
  onStarted: (jobId: string) => void
}) {
  const { t } = useTranslation()
  const [databaseId, setDatabaseId] = useState(initialDatabaseId ?? '')
  const [scope, setScope] = useState<'all' | 'choose'>('all')
  const [tables, setTables] = useState<string[] | null>(null)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [filter, setFilter] = useState('')
  const [anon, setAnon] = useState<AnonymizeOptions | null>(null)
  const [dests, setDests] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (open) {
      setDatabaseId(initialDatabaseId ?? '')
      setScope('all')
      setTables(null)
      setPicked(new Set())
      setFilter('')
      setAnon(null)
      setDests([])
      setError(null)
    }
  }, [open, initialDatabaseId])

  useEffect(() => {
    if (scope !== 'choose' || !databaseId) return
    let alive = true
    setTables(null)
    setError(null)
    databasesApi
      .scanMetadata(databaseId)
      .then((m) => alive && setTables(m.map(qualified).sort()))
      .catch((e) => alive && setError(e instanceof ApiError ? e.message : t('dumps.export.tablesFailed')))
    return () => {
      alive = false
    }
  }, [scope, databaseId, t])

  const visible = useMemo(() => (tables ?? []).filter((n) => n.toLowerCase().includes(filter.toLowerCase())), [tables, filter])
  const canStart = !!databaseId && !busy && (scope === 'all' || picked.size > 0) && (anon === null || anonReady(anon))

  async function start() {
    setBusy(true)
    setError(null)
    try {
      const { job_id } = await dumpsApi.startExport(databaseId, scope === 'choose' ? [...picked] : undefined, anon ? cleanAnon(anon) : undefined, dests)
      onStarted(job_id)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.export.failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t('dumps.export.title')}
      width="max-w-2xl"
      footer={
        <>
          <button onClick={onClose} className={btnSecondary}>
            {t('common.cancel')}
          </button>
          <button onClick={start} disabled={!canStart} className={btnPrimary}>
            {busy ? t('dumps.export.starting') : t('dumps.export.start')}
          </button>
        </>
      }
    >
      <div className="space-y-4">
        <p className="text-sm text-muted-foreground">{t('dumps.export.intro')}</p>
        <Field label={t('dumps.database')}>
          {(id) => (
            <select id={id} value={databaseId} onChange={(e) => { setDatabaseId(e.target.value); setPicked(new Set()) }} className={inputClass}>
              <option value="" disabled>
                {t('common.selectDatabase')}
              </option>
              {databases.map((d) => (
                <option key={d.id} value={d.id}>
                  {d.name} ({d.engine_type})
                </option>
              ))}
            </select>
          )}
        </Field>

        <fieldset className="space-y-2">
          <legend className="mb-1 text-xs font-medium text-muted-foreground">{t('dumps.export.scope')}</legend>
          <label className="flex items-center gap-2 text-sm">
            <input type="radio" name="export-scope" checked={scope === 'all'} onChange={() => setScope('all')} />
            {t('dumps.export.scopeAll')}
          </label>
          <label className="flex items-center gap-2 text-sm">
            <input type="radio" name="export-scope" checked={scope === 'choose'} onChange={() => setScope('choose')} />
            {t('dumps.export.scopeChoose')}
          </label>
        </fieldset>

        {scope === 'choose' && (
          <div className="space-y-2">
            <input aria-label={t('dumps.export.searchTables')} placeholder={t('dumps.export.searchTables')} value={filter} onChange={(e) => setFilter(e.target.value)} className={inputClass} />
            {tables === null && !error ? (
              <p className="text-sm text-muted-foreground">{t('dumps.export.loadingTables')}</p>
            ) : (
              <>
                <div className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>{t('dumps.export.selected', { count: picked.size })}</span>
                  <span className="space-x-3">
                    <button type="button" className="underline" onClick={() => setPicked(new Set([...picked, ...visible]))}>
                      {t('dumps.export.selectShown')}
                    </button>
                    <button type="button" className="underline" onClick={() => setPicked(new Set())}>
                      {t('dumps.export.clear')}
                    </button>
                  </span>
                </div>
                <ul className="max-h-52 divide-y divide-border overflow-auto rounded-md border border-border">
                  {visible.map((n) => (
                    <li key={n}>
                      <label className="flex cursor-pointer items-center gap-2 px-3 py-1.5 text-sm hover:bg-muted">
                        <input
                          type="checkbox"
                          checked={picked.has(n)}
                          onChange={(e) => {
                            const next = new Set(picked)
                            if (e.target.checked) next.add(n)
                            else next.delete(n)
                            setPicked(next)
                          }}
                        />
                        {n}
                      </label>
                    </li>
                  ))}
                  {visible.length === 0 && <li className="px-3 py-2 text-sm text-muted-foreground">{t('dumps.export.noTables')}</li>}
                </ul>
              </>
            )}
          </div>
        )}
        {databaseId && <AnonymizePanel databaseId={databaseId} tables={scope === 'choose' ? [...picked] : undefined} value={anon} onChange={setAnon} />}
        <DestinationPicker value={dests} onChange={setDests} />
        <ErrorNote message={error} />
      </div>
    </Modal>
  )
}
