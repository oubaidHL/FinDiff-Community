// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import Modal from '@/components/ui/Modal'
import type { MonitoredDatabase } from '@/api/databases'
import { dumpsApi } from '@/api/dumps'
import { ApiError } from '@/api/client'
import { SCHEDULE_PRESETS } from '@/lib/dumpUtils'
import AnonymizePanel from './AnonymizePanel'
import DestinationPicker from './DestinationPicker'
import { anonReady, cleanAnon, type AnonymizeOptions } from '@/api/anonymize'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from './ui'

export default function ScheduleModal({
  open,
  databases,
  onClose,
  onSaved,
}: {
  open: boolean
  databases: MonitoredDatabase[]
  onClose: () => void
  onSaved: () => void
}) {
  const { t } = useTranslation()
  const [kind, setKind] = useState<'export' | 'import'>('export')
  const [name, setName] = useState('')
  const [databaseId, setDatabaseId] = useState('')
  const [sourceId, setSourceId] = useState('')
  const [preset, setPreset] = useState<string>('1440')
  const [custom, setCustom] = useState(60)
  const [firstRun, setFirstRun] = useState('')
  const [keepLast, setKeepLast] = useState(7)
  const [mode, setMode] = useState<'append' | 'replace'>('replace')
  const [createMissing, setCreateMissing] = useState(false)
  const [confirm, setConfirm] = useState('')
  const [anon, setAnon] = useState<AnonymizeOptions | null>(null)
  const [dests, setDests] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (open) {
      setKind('export')
      setName('')
      setDatabaseId('')
      setSourceId('')
      setPreset('1440')
      setCustom(60)
      setFirstRun('')
      setKeepLast(7)
      setMode('replace')
      setCreateMissing(false)
      setConfirm('')
      setAnon(null)
      setDests([])
      setError(null)
    }
  }, [open])

  const target = databases.find((d) => d.id === databaseId)
  const minutes = preset === 'custom' ? custom : Number(preset)
  const needsConfirm = kind === 'import' && mode === 'replace'
  const valid = name.trim() !== '' && !!databaseId && (kind === 'export' || (!!sourceId && sourceId !== databaseId)) && minutes >= 5 && (!needsConfirm || confirm === target?.name) && (kind !== 'export' || anon === null || anonReady(anon))

  async function save() {
    setBusy(true)
    setError(null)
    try {
      await dumpsApi.createSchedule({
        name: name.trim(),
        kind,
        database_id: databaseId,
        source_database_id: kind === 'import' ? sourceId : undefined,
        options: kind === 'import' ? { mode, ...(createMissing ? { create_missing: true } : {}) } : { ...(anon ? { anonymize: cleanAnon(anon) } : {}), ...(dests.length > 0 ? { destinations: dests } : {}) },
        interval_minutes: minutes,
        first_run_at: firstRun ? new Date(firstRun).toISOString() : undefined,
        keep_last: kind === 'export' ? keepLast : 0,
        enabled: true,
        confirm_name: needsConfirm ? confirm : undefined,
      })
      onSaved()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.schedules.failed'))
    } finally {
      setBusy(false)
    }
  }

  const dbOptions = (
    <>
      <option value="" disabled>
        {t('common.selectDatabase')}
      </option>
      {databases.map((d) => (
        <option key={d.id} value={d.id}>
          {d.name} ({d.engine_type})
        </option>
      ))}
    </>
  )

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t('dumps.schedules.new')}
      width="max-w-2xl"
      footer={
        <>
          <button onClick={onClose} className={btnSecondary}>
            {t('common.cancel')}
          </button>
          <button onClick={save} disabled={!valid || busy} className={btnPrimary}>
            {busy ? t('common.saving') : t('common.save')}
          </button>
        </>
      }
    >
      <div className="space-y-4">
        <fieldset className="flex gap-4">
          <legend className="mb-1 text-xs font-medium text-muted-foreground">{t('dumps.schedules.kind')}</legend>
          <label className="flex items-center gap-2 text-sm">
            <input type="radio" name="sched-kind" checked={kind === 'export'} onChange={() => setKind('export')} />
            {t('dumps.schedules.kindExport')}
          </label>
          <label className="flex items-center gap-2 text-sm">
            <input type="radio" name="sched-kind" checked={kind === 'import'} onChange={() => setKind('import')} />
            {t('dumps.schedules.kindImport')}
          </label>
        </fieldset>
        <p className="text-xs text-muted-foreground">{kind === 'export' ? t('dumps.schedules.exportHelp') : t('dumps.schedules.importHelp')}</p>

        <Field label={t('dumps.schedules.name')}>{(id) => <input id={id} value={name} onChange={(e) => setName(e.target.value)} className={inputClass} />}</Field>

        {kind === 'import' && (
          <Field label={t('dumps.schedules.sourceDb')}>
            {(id) => (
              <select id={id} value={sourceId} onChange={(e) => setSourceId(e.target.value)} className={inputClass}>
                {dbOptions}
              </select>
            )}
          </Field>
        )}
        <Field label={kind === 'export' ? t('dumps.database') : t('dumps.schedules.targetDb')}>
          {(id) => (
            <select id={id} value={databaseId} onChange={(e) => setDatabaseId(e.target.value)} className={inputClass}>
              {dbOptions}
            </select>
          )}
        </Field>

        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('dumps.schedules.every')}>
            {(id) => (
              <select id={id} value={preset} onChange={(e) => setPreset(e.target.value)} className={inputClass}>
                {SCHEDULE_PRESETS.map((p) => (
                  <option key={p.key} value={p.minutes}>
                    {t(`dumps.schedules.preset.${p.key}`)}
                  </option>
                ))}
                <option value="custom">{t('dumps.schedules.preset.custom')}</option>
              </select>
            )}
          </Field>
          {preset === 'custom' ? (
            <Field label={t('dumps.schedules.minutes')} hint={t('dumps.schedules.minutesHelp')}>
              {(id) => <input id={id} type="number" min={5} max={43200} value={custom} onChange={(e) => setCustom(Number(e.target.value))} className={inputClass} />}
            </Field>
          ) : kind === 'export' ? (
            <Field label={t('dumps.schedules.keepLast')} hint={t('dumps.schedules.keepLastHelp')}>
              {(id) => <input id={id} type="number" min={0} max={365} value={keepLast} onChange={(e) => setKeepLast(Number(e.target.value))} className={inputClass} />}
            </Field>
          ) : null}
        </div>
        {preset === 'custom' && kind === 'export' && (
          <Field label={t('dumps.schedules.keepLast')} hint={t('dumps.schedules.keepLastHelp')}>
            {(id) => <input id={id} type="number" min={0} max={365} value={keepLast} onChange={(e) => setKeepLast(Number(e.target.value))} className={inputClass} />}
          </Field>
        )}

        <Field label={t('dumps.schedules.firstRun')} hint={t('dumps.schedules.firstRunHelp')}>
          {(id) => <input id={id} type="datetime-local" value={firstRun} onChange={(e) => setFirstRun(e.target.value)} className={inputClass} />}
        </Field>

        {kind === 'import' && (
          <>
            <fieldset className="space-y-2">
              <legend className="mb-1 text-xs font-medium text-muted-foreground">{t('dumps.import.mode')}</legend>
              <label className="flex items-center gap-2 text-sm">
                <input type="radio" name="sched-mode" checked={mode === 'replace'} onChange={() => setMode('replace')} />
                {t('dumps.import.modeReplace')}
              </label>
              <label className="flex items-center gap-2 text-sm">
                <input type="radio" name="sched-mode" checked={mode === 'append'} onChange={() => setMode('append')} />
                {t('dumps.import.modeAppend')}
              </label>
            </fieldset>
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={createMissing} onChange={(e) => setCreateMissing(e.target.checked)} />
              {t('dumps.import.createMissing')}
            </label>
            {needsConfirm && target && (
              <Field label={t('dumps.import.confirmLabel', { name: target.name })} hint={t('dumps.schedules.confirmHint')}>
                {(id) => <input id={id} value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" className={inputClass} />}
              </Field>
            )}
          </>
        )}
        {kind === 'export' && databaseId && <AnonymizePanel databaseId={databaseId} value={anon} onChange={setAnon} />}
        {kind === 'export' && <DestinationPicker value={dests} onChange={setDests} />}
        <ErrorNote message={error} />
      </div>
    </Modal>
  )
}
