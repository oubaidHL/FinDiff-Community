// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { statisticsApi, type StatsSettings } from '@/api/statistics'
import { ApiError } from '@/api/client'
import Modal from '@/components/ui/Modal'
import ListInput from '@/components/ui/ListInput'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from '@/components/dumps/ui'

const NUMBERS = [
  ['interval_minutes', 'interval', 15],
  ['large_rows', 'large', 1],
  ['max_age_days', 'age', 0],
  ['grace_hours', 'grace', 0],
] as const
const RULES = ['stale', 'missing', 'locked'] as const
const RUN_RULES = ['failed', 'slow'] as const

// Mounted when it is opened, so it starts from the saved settings each time.
export default function SettingsDialog({ databaseId, name, engine, settings, onClose, onSaved }: { databaseId: string; name: string; engine: string; settings: StatsSettings; onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation()
  const [form, setForm] = useState(settings)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const set = (change: Partial<StatsSettings>) => setForm((f) => ({ ...f, ...change }))
  const hasRuns = engine === 'oracle'

  async function save() {
    setBusy(true)
    setError(null)
    try {
      await statisticsApi.saveSettings(databaseId, form)
      onSaved()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('statistics.form.saveFailed'))
      setBusy(false)
    }
  }

  const number = (key: (typeof NUMBERS)[number][0] | 'no_run_hours', label: string, min: number) => (
    <Field key={key} label={t(`statistics.form.${label}`)} hint={t(`statistics.form.${label}Hint`)}>
      {(id) => <input id={id} type="number" min={min} step={1} value={Number.isNaN(form[key]) ? '' : form[key]} onChange={(e) => set({ [key]: e.target.valueAsNumber })} className={inputClass} />}
    </Field>
  )
  const valid = [form.interval_minutes, form.large_rows, form.max_age_days, form.grace_hours, form.no_run_hours].every(Number.isInteger)
  const box = (key: 'enabled' | (typeof RULES)[number] | (typeof RUN_RULES)[number]) => (
    <label key={key} className="flex items-start gap-2 text-sm text-foreground">
      <input type="checkbox" className="mt-0.5" checked={form[key]} onChange={(e) => set({ [key]: e.target.checked })} />
      {t(`statistics.form.${key}`)}
    </label>
  )

  return (
    <Modal
      open
      onClose={onClose}
      title={t('statistics.form.title', { name })}
      width="max-w-2xl"
      footer={
        <>
          <button onClick={onClose} className={btnSecondary}>{t('common.cancel')}</button>
          <button onClick={save} disabled={busy || !valid} className={btnPrimary}>{busy ? t('common.saving') : t('common.save')}</button>
        </>
      }
    >
      <div className="space-y-4">
        {box('enabled')}
        <div className="grid gap-4 sm:grid-cols-2">
          {NUMBERS.map(([key, label, min]) => number(key, label, min))}
          {hasRuns && number('no_run_hours', 'noRun', 0)}
        </div>
        <fieldset className="space-y-2">
          <legend className="mb-2 text-xs font-medium text-muted-foreground">{t('statistics.form.alertOn')}</legend>
          {RULES.map(box)}
          {hasRuns && RUN_RULES.map(box)}
        </fieldset>
        {hasRuns && (
          <Field label={t('statistics.form.jobs')} hint={t('statistics.form.jobsHint')}>
            {(id) => <ListInput id={id} value={form.jobs} onChange={(jobs) => set({ jobs })} className={inputClass} placeholder="DWH.NIGHTLY_*" />}
          </Field>
        )}
        <ErrorNote message={error} />
      </div>
    </Modal>
  )
}
