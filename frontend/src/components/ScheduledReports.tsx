// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Play, Trash2 } from 'lucide-react'
import Modal from '@/components/ui/Modal'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import { useDatabases } from '@/components/layout/DatabaseSelect'
import { parseRecipients, reportSchedulesApi, type ReportSchedule } from '@/api/reports'
import { ApiError } from '@/api/client'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from '@/components/dumps/ui'
import { cn } from '@/lib/utils'

const WEEKDAYS = [0, 1, 2, 3, 4, 5, 6]

// Emails the compliance PDF for the previous full week/month on a schedule.
export default function ScheduledReports() {
  const { t } = useTranslation()
  const { databases } = useDatabases()
  const [list, setList] = useState<ReportSchedule[]>([])
  const [open, setOpen] = useState(false)
  const [remove, setRemove] = useState<ReportSchedule | null>(null)
  const [note, setNote] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)

  const [name, setName] = useState('')
  const [databaseId, setDatabaseId] = useState('')
  const [frequency, setFrequency] = useState<'weekly' | 'monthly'>('weekly')
  const [weekday, setWeekday] = useState(1)
  const [dom, setDom] = useState(1)
  const [hour, setHour] = useState(6)
  const [recipients, setRecipients] = useState('')
  const [busy, setBusy] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)

  const refresh = useCallback(() => {
    reportSchedulesApi.list().then(setList).catch(() => setError(t('reports.loadFailed')))
  }, [t])
  useEffect(() => {
    refresh()
  }, [refresh])

  const dbName = (id: string) => databases.find((d) => d.id === id)?.name ?? '?'

  function openForm() {
    setName('')
    setDatabaseId('')
    setFrequency('weekly')
    setWeekday(1)
    setDom(1)
    setHour(6)
    setRecipients('')
    setFormError(null)
    setOpen(true)
  }

  async function save() {
    setBusy(true)
    setFormError(null)
    try {
      await reportSchedulesApi.create({ name: name.trim(), database_id: databaseId, frequency, weekday, day_of_month: dom, hour_utc: hour, recipients: parseRecipients(recipients), enabled: true })
      setOpen(false)
      refresh()
    } catch (e) {
      setFormError(e instanceof ApiError ? e.message : t('reports.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  async function sendNow(s: ReportSchedule) {
    setNote(null)
    setError(null)
    try {
      await reportSchedulesApi.runNow(s.id)
      setNote(t('reports.sent', { name: s.name }))
      refresh()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('reports.sendFailed'))
      refresh()
    }
  }

  async function toggle(s: ReportSchedule) {
    await reportSchedulesApi
      .update(s.id, { name: s.name, database_id: s.database_id, frequency: s.frequency, weekday: s.weekday, day_of_month: s.day_of_month, hour_utc: s.hour_utc, recipients: s.recipients, enabled: !s.enabled })
      .catch((e) => setError(e instanceof ApiError ? e.message : t('reports.saveFailed')))
    refresh()
  }

  const valid = name.trim() !== '' && !!databaseId && parseRecipients(recipients).length > 0

  return (
    <section aria-labelledby="reports-title" className="rounded-lg border border-border bg-card p-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 id="reports-title" className="text-sm font-semibold text-foreground">
            {t('reports.title')}
          </h2>
          <p className="mt-1 max-w-2xl text-sm text-muted-foreground">{t('reports.description')}</p>
        </div>
        <button onClick={openForm} className={btnPrimary}>
          {t('reports.new')}
        </button>
      </div>

      <div className="mt-3 space-y-2">
        <ErrorNote message={error} />
        {note && (
          <p role="status" className="text-sm text-diff-insert">
            {note}
          </p>
        )}
      </div>

      {list.length === 0 ? (
        <p className="mt-3 text-sm text-muted-foreground">{t('reports.none')}</p>
      ) : (
        <div className="mt-3 overflow-x-auto">
          <table className="w-full text-sm">
            <caption className="sr-only">{t('reports.title')}</caption>
            <thead>
              <tr className="text-left text-xs text-muted-foreground">
                <th scope="col" className="pb-2 font-medium">{t('reports.name')}</th>
                <th scope="col" className="pb-2 font-medium">{t('reports.database')}</th>
                <th scope="col" className="pb-2 font-medium">{t('reports.when')}</th>
                <th scope="col" className="pb-2 font-medium">{t('reports.recipients')}</th>
                <th scope="col" className="pb-2 font-medium">{t('reports.next')}</th>
                <th scope="col" className="pb-2 font-medium">{t('reports.last')}</th>
                <th scope="col" className="pb-2 text-right font-medium">{t('dumps.col.actions')}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {list.map((s) => (
                <tr key={s.id} className={cn(!s.enabled && 'opacity-60')}>
                  <td className="py-2 pr-3 font-medium text-foreground">{s.name}</td>
                  <td className="py-2 pr-3">{dbName(s.database_id)}</td>
                  <td className="py-2 pr-3 text-xs">
                    {s.frequency === 'weekly'
                      ? t('reports.whenWeekly', { day: t(`reports.weekday.${s.weekday}`), hour: String(s.hour_utc).padStart(2, '0') })
                      : t('reports.whenMonthly', { day: s.day_of_month, hour: String(s.hour_utc).padStart(2, '0') })}
                  </td>
                  <td className="max-w-48 truncate py-2 pr-3 text-xs" title={s.recipients.join(', ')}>
                    {s.recipients.join(', ')}
                  </td>
                  <td className="whitespace-nowrap py-2 pr-3 text-xs text-muted-foreground">{s.enabled ? new Date(s.next_run_at).toLocaleString() : t('reports.paused')}</td>
                  <td className="max-w-56 py-2 pr-3 text-xs">
                    {s.last_status === 'PENDING' ? (
                      <span className="text-muted-foreground">{t('reports.pending')}</span>
                    ) : s.last_status === 'OK' ? (
                      <span className="text-diff-insert">{t('reports.okFor', { period: s.last_period })}</span>
                    ) : (
                      <span className="text-diff-delete" title={s.last_error}>
                        {t('reports.failed')}: {s.last_error}
                      </span>
                    )}
                  </td>
                  <td className="whitespace-nowrap py-2 text-right">
                    <button className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground" aria-label={t('reports.sendNow')} title={t('reports.sendNow')} onClick={() => sendNow(s)}>
                      <Play size={15} />
                    </button>
                    <button className="rounded-md px-2 py-1 text-xs font-medium text-muted-foreground hover:bg-muted hover:text-foreground" onClick={() => toggle(s)}>
                      {s.enabled ? t('dumps.schedules.pause') : t('dumps.schedules.resume')}
                    </button>
                    <button className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground" aria-label={t('dumps.action.delete')} title={t('dumps.action.delete')} onClick={() => setRemove(s)}>
                      <Trash2 size={15} />
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t('reports.new')}
        width="max-w-lg"
        footer={
          <>
            <button onClick={() => setOpen(false)} className={btnSecondary}>
              {t('common.cancel')}
            </button>
            <button onClick={save} disabled={!valid || busy} className={btnPrimary}>
              {busy ? t('common.saving') : t('common.save')}
            </button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label={t('reports.name')}>{(id) => <input id={id} value={name} onChange={(e) => setName(e.target.value)} className={inputClass} />}</Field>
          <Field label={t('reports.database')}>
            {(id) => (
              <select id={id} value={databaseId} onChange={(e) => setDatabaseId(e.target.value)} className={inputClass}>
                <option value="" disabled>
                  {t('common.selectDatabase')}
                </option>
                {databases.map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.name}
                  </option>
                ))}
              </select>
            )}
          </Field>
          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={t('reports.frequency')}>
              {(id) => (
                <select id={id} value={frequency} onChange={(e) => setFrequency(e.target.value as 'weekly' | 'monthly')} className={inputClass}>
                  <option value="weekly">{t('reports.weekly')}</option>
                  <option value="monthly">{t('reports.monthly')}</option>
                </select>
              )}
            </Field>
            {frequency === 'weekly' ? (
              <Field label={t('reports.onDay')}>
                {(id) => (
                  <select id={id} value={weekday} onChange={(e) => setWeekday(Number(e.target.value))} className={inputClass}>
                    {WEEKDAYS.map((d) => (
                      <option key={d} value={d}>
                        {t(`reports.weekday.${d}`)}
                      </option>
                    ))}
                  </select>
                )}
              </Field>
            ) : (
              <Field label={t('reports.onDate')} hint={t('reports.onDateHelp')}>
                {(id) => <input id={id} type="number" min={1} max={28} value={dom} onChange={(e) => setDom(Number(e.target.value))} className={inputClass} />}
              </Field>
            )}
            <Field label={t('reports.hour')} hint="UTC">
              {(id) => <input id={id} type="number" min={0} max={23} value={hour} onChange={(e) => setHour(Number(e.target.value))} className={inputClass} />}
            </Field>
          </div>
          <p className="text-xs text-muted-foreground">{frequency === 'weekly' ? t('reports.coversWeekly') : t('reports.coversMonthly')}</p>
          <Field label={t('reports.recipients')} hint={t('reports.recipientsHelp')}>
            {(id) => <textarea id={id} rows={2} value={recipients} onChange={(e) => setRecipients(e.target.value)} className={inputClass} />}
          </Field>
          <ErrorNote message={formError} />
        </div>
      </Modal>
      <ConfirmDialog
        open={!!remove}
        danger
        title={t('reports.deleteTitle')}
        message={t('reports.deleteMessage', { name: remove?.name ?? '' })}
        confirmLabel={t('common.delete')}
        onConfirm={async () => {
          if (remove) await reportSchedulesApi.remove(remove.id).catch(() => undefined)
          setRemove(null)
          refresh()
        }}
        onCancel={() => setRemove(null)}
      />
    </section>
  )
}
