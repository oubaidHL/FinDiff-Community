// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import Modal from '@/components/ui/Modal'
import type { MonitoredDatabase } from '@/api/databases'
import { dumpsApi, type DumpJob } from '@/api/dumps'
import { ApiError } from '@/api/client'
import { formatBytes } from '@/lib/dumpUtils'
import { btnDanger, btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from './ui'

export default function ImportModal({
  open,
  databases,
  jobs,
  initialSourceJobId,
  onClose,
  onStarted,
  onNeedWriteAccess,
}: {
  open: boolean
  databases: MonitoredDatabase[]
  jobs: DumpJob[]
  initialSourceJobId?: string
  onClose: () => void
  onStarted: (jobId: string) => void
  onNeedWriteAccess: (databaseId: string) => void
}) {
  const { t } = useTranslation()
  const [targetId, setTargetId] = useState('')
  const [sourceId, setSourceId] = useState('')
  const [mode, setMode] = useState<'append' | 'replace'>('append')
  const [skipMissing, setSkipMissing] = useState(false)
  const [createMissing, setCreateMissing] = useState(false)
  const [confirm, setConfirm] = useState('')
  const [access, setAccess] = useState<{ enabled: boolean; engine_supported: boolean } | null>(null)
  const [busy, setBusy] = useState<'dry' | 'run' | 'upload' | null>(null)
  const [error, setError] = useState<string | null>(null)
  const fileRef = useRef<HTMLInputElement>(null)

  const sources = jobs.filter((j) => (j.kind === 'export' || j.kind === 'upload') && j.status === 'succeeded' && j.has_file)
  const target = databases.find((d) => d.id === targetId)

  useEffect(() => {
    if (open) {
      setTargetId('')
      setSourceId(initialSourceJobId ?? '')
      setMode('append')
      setSkipMissing(false)
      setConfirm('')
      setAccess(null)
      setError(null)
      setBusy(null)
    }
  }, [open, initialSourceJobId])

  useEffect(() => {
    setAccess(null)
    if (!targetId) return
    let alive = true
    dumpsApi
      .importConnection(targetId)
      .then((a) => alive && setAccess(a))
      .catch(() => alive && setAccess({ enabled: false, engine_supported: true }))
    return () => {
      alive = false
    }
  }, [targetId])

  async function start(dryRun: boolean) {
    setBusy(dryRun ? 'dry' : 'run')
    setError(null)
    try {
      const { job_id } = await dumpsApi.startImport(targetId, {
        source_job_id: sourceId,
        mode,
        dry_run: dryRun,
        skip_missing_tables: skipMissing && !createMissing,
        create_missing: createMissing || undefined,
        confirm_name: mode === 'replace' && !dryRun ? confirm : undefined,
      })
      onStarted(job_id)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.import.failed'))
    } finally {
      setBusy(null)
    }
  }

  async function upload(file: File) {
    setBusy('upload')
    setError(null)
    try {
      const { job_id } = await dumpsApi.upload(file)
      setSourceId(job_id)
      onStarted(job_id) // refresh the list so the new upload appears as a source
    } catch (e) {
      setError(e instanceof Error ? e.message : t('dumps.import.uploadFailed'))
    } finally {
      setBusy(null)
      if (fileRef.current) fileRef.current.value = ''
    }
  }

  const ready = !!targetId && !!sourceId && access?.enabled === true && busy === null
  const confirmOk = mode !== 'replace' || (!!target && confirm === target.name)

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t('dumps.import.title')}
      width="max-w-xl"
      footer={
        <>
          <button onClick={onClose} className={btnSecondary}>
            {t('common.cancel')}
          </button>
          <button onClick={() => start(true)} disabled={!ready} className={btnSecondary}>
            {busy === 'dry' ? t('dumps.import.checking') : t('dumps.import.dryRun')}
          </button>
          <button onClick={() => start(false)} disabled={!ready || !confirmOk} className={mode === 'replace' ? btnDanger : btnPrimary}>
            {busy === 'run' ? t('dumps.import.starting') : t('dumps.import.run')}
          </button>
        </>
      }
    >
      <div className="space-y-4">
        <p className="rounded-md bg-diff-update-bg px-3 py-2 text-sm text-diff-update">{t('dumps.import.warning')}</p>

        <Field label={t('dumps.import.target')}>
          {(id) => (
            <select id={id} value={targetId} onChange={(e) => setTargetId(e.target.value)} className={inputClass}>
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

        {targetId && access && !access.engine_supported && <ErrorNote message={t('dumps.import.engineUnsupported', { engine: target?.engine_type })} />}
        {targetId && access && access.engine_supported && !access.enabled && (
          <div role="status" className="space-y-2 rounded-md border border-border px-3 py-2 text-sm">
            <p>{t('dumps.import.noWriteAccess')}</p>
            <button type="button" className="font-medium text-primary underline" onClick={() => onNeedWriteAccess(targetId)}>
              {t('dumps.import.setupWriteAccess')}
            </button>
          </div>
        )}

        <Field label={t('dumps.import.source')}>
          {(id) => (
            <select id={id} value={sourceId} onChange={(e) => setSourceId(e.target.value)} className={inputClass}>
              <option value="" disabled>
                {sources.length === 0 ? t('dumps.import.noSources') : t('dumps.import.pickSource')}
              </option>
              {sources.map((j) => (
                <option key={j.id} value={j.id}>
                  {j.database_name || '?'} · {t(`dumps.kind.${j.kind}`)} · {new Date(j.created_at).toLocaleString()} · {formatBytes(j.file_bytes)}
                </option>
              ))}
            </select>
          )}
        </Field>
        <div>
          <input ref={fileRef} type="file" accept=".fdump,application/octet-stream" aria-label={t('dumps.import.uploadNew')} disabled={busy !== null} onChange={(e) => e.target.files?.[0] && upload(e.target.files[0])} className="block w-full text-xs text-muted-foreground file:mr-3 file:rounded-md file:border file:border-border file:bg-background file:px-3 file:py-1.5 file:text-sm file:font-medium file:text-foreground" />
          {busy === 'upload' && <p className="mt-1 text-xs text-muted-foreground">{t('dumps.import.uploading')}</p>}
        </div>

        <fieldset className="space-y-2">
          <legend className="mb-1 text-xs font-medium text-muted-foreground">{t('dumps.import.mode')}</legend>
          <label className="flex items-start gap-2 text-sm">
            <input className="mt-1" type="radio" name="import-mode" checked={mode === 'append'} onChange={() => setMode('append')} />
            <span>
              {t('dumps.import.modeAppend')}
              <span className="block text-xs text-muted-foreground">{t('dumps.import.modeAppendHelp')}</span>
            </span>
          </label>
          <label className="flex items-start gap-2 text-sm">
            <input className="mt-1" type="radio" name="import-mode" checked={mode === 'replace'} onChange={() => setMode('replace')} />
            <span>
              {t('dumps.import.modeReplace')}
              <span className="block text-xs text-muted-foreground">{t('dumps.import.modeReplaceHelp')}</span>
            </span>
          </label>
        </fieldset>

        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1"
            checked={createMissing}
            onChange={(e) => {
              setCreateMissing(e.target.checked)
              if (e.target.checked) setSkipMissing(false)
            }}
          />
          <span>
            {t('dumps.import.createMissing')}
            <span className="block text-xs text-muted-foreground">{t('dumps.import.createMissingHelp')}</span>
          </span>
        </label>

        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={skipMissing && !createMissing}
            disabled={createMissing}
            onChange={(e) => setSkipMissing(e.target.checked)}
          />
          {t('dumps.import.skipMissing')}
        </label>

        {mode === 'replace' && target && (
          <Field label={t('dumps.import.confirmLabel', { name: target.name })} hint={t('dumps.import.confirmHint')}>
            {(id) => <input id={id} value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" className={inputClass} />}
          </Field>
        )}
        <ErrorNote message={error} />
      </div>
    </Modal>
  )
}
