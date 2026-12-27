// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Loader2, Play, Plus, Trash2 } from 'lucide-react'
import { driftWatchesApi, type DriftWatch, type DriftWatchStatus } from '@/api/drift'
import { ApiError } from '@/api/client'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import { useDatabases } from '@/components/layout/DatabaseSelect'
import { useAuth } from '@/hooks/useAuth'
import { hasRole } from '@/lib/roles'
import { cn } from '@/lib/utils'

const STATUS_STYLE: Record<DriftWatchStatus, string> = {
  OK: 'bg-diff-insert-bg text-diff-insert',
  DRIFT: 'bg-diff-update-bg text-diff-update',
  ERROR: 'bg-diff-delete-bg text-diff-delete',
  PENDING: 'bg-muted text-muted-foreground',
}

const INTERVALS = [15, 30, 60, 360, 1440]
const inputClass = 'rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2'

function describeInterval(minutes: number, t: (k: string, o?: Record<string, unknown>) => string): string {
  if (minutes % 1440 === 0) return t('driftWatches.everyDays', { count: minutes / 1440 })
  if (minutes % 60 === 0) return t('driftWatches.everyHours', { count: minutes / 60 })
  return t('driftWatches.everyMinutes', { count: minutes })
}

export default function ScheduledDriftChecks() {
  const { t } = useTranslation()
  const { user } = useAuth()
  const { databases } = useDatabases()
  const isAdmin = hasRole(user, 'admin')
  const isEditor = hasRole(user, 'editor')

  const [watches, setWatches] = useState<DriftWatch[]>([])
  const [loading, setLoading] = useState(true)
  const [running, setRunning] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [showForm, setShowForm] = useState(false)
  const [pendingDelete, setPendingDelete] = useState<DriftWatch | null>(null)
  const [name, setName] = useState('')
  const [a, setA] = useState('')
  const [b, setB] = useState('')
  const [interval, setIntervalMin] = useState(60)

  const dbName = (id: string) => databases.find((d) => d.id === id)?.name ?? id

  function load() {
    driftWatchesApi
      .list()
      .then((w) => setWatches(w ?? []))
      .catch(() => setError(t('common.loadFailed')))
      .finally(() => setLoading(false))
  }
  useEffect(load, [])

  async function run(id: string) {
    setRunning(id)
    setError(null)
    try {
      const updated = await driftWatchesApi.run(id)
      setWatches((ws) => ws.map((w) => (w.id === id ? updated : w)))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('driftWatches.runFailed'))
    } finally {
      setRunning(null)
    }
  }

  async function create() {
    setError(null)
    try {
      await driftWatchesApi.create({ name, database_a_id: a, database_b_id: b, interval_minutes: interval })
      setShowForm(false)
      setName('')
      load()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('driftWatches.createFailed'))
    }
  }

  async function toggle(w: DriftWatch) {
    setError(null)
    try {
      await driftWatchesApi.update(w.id, { name: w.name, database_a_id: w.database_a_id, database_b_id: w.database_b_id, interval_minutes: w.interval_minutes, enabled: !w.enabled })
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('driftWatches.actionFailed'))
    }
    load()
  }

  async function remove(w: DriftWatch) {
    setPendingDelete(null)
    setError(null)
    try {
      await driftWatchesApi.remove(w.id)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('driftWatches.actionFailed'))
    }
    load()
  }

  return (
    <section className="mt-8 rounded-lg border border-border bg-card p-5" aria-labelledby="scheduled-drift-title">
      <div className="mb-3 flex items-start justify-between gap-4">
        <div>
          <h2 id="scheduled-drift-title" className="text-sm font-semibold text-foreground">{t('driftWatches.title')}</h2>
          <p className="text-xs text-muted-foreground">{t('driftWatches.description')}</p>
        </div>
        {isAdmin && (
          <button onClick={() => setShowForm((v) => !v)} className="flex shrink-0 items-center gap-1.5 rounded-md border border-border px-2 py-1 text-xs font-medium text-foreground hover:bg-muted">
            <Plus size={12} /> {t('driftWatches.add')}
          </button>
        )}
      </div>

      {error && <p role="alert" className="mb-3 rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{error}</p>}

      {showForm && isAdmin && (
        <div className="mb-4 flex flex-wrap items-end gap-3 rounded-md border border-border p-3">
          <div>
            <label htmlFor="dw-name" className="mb-1 block text-xs font-medium text-muted-foreground">{t('driftWatches.name')}</label>
            <input aria-label={t('driftWatches.name')} id="dw-name" value={name} onChange={(e) => setName(e.target.value)} className={inputClass} />
          </div>
          <div>
            <label htmlFor="dw-a" className="mb-1 block text-xs font-medium text-muted-foreground">{t('driftWatches.databaseA')}</label>
            <select aria-label={t('driftWatches.databaseA')} id="dw-a" value={a} onChange={(e) => setA(e.target.value)} className={inputClass}>
              <option value="">—</option>
              {databases.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
            </select>
          </div>
          <div>
            <label htmlFor="dw-b" className="mb-1 block text-xs font-medium text-muted-foreground">{t('driftWatches.databaseB')}</label>
            <select aria-label={t('driftWatches.databaseB')} id="dw-b" value={b} onChange={(e) => setB(e.target.value)} className={inputClass}>
              <option value="">—</option>
              {databases.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
            </select>
          </div>
          <div>
            <label htmlFor="dw-int" className="mb-1 block text-xs font-medium text-muted-foreground">{t('driftWatches.interval')}</label>
            <select aria-label={t('driftWatches.interval')} id="dw-int" value={interval} onChange={(e) => setIntervalMin(Number(e.target.value))} className={inputClass}>
              {INTERVALS.map((m) => <option key={m} value={m}>{describeInterval(m, t)}</option>)}
            </select>
          </div>
          <button onClick={create} disabled={!name.trim() || !a || !b || a === b} className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground disabled:opacity-50">
            {t('driftWatches.create')}
          </button>
          <p className="basis-full text-[11px] text-muted-foreground">{t('driftWatches.costHint')}</p>
        </div>
      )}

      {loading ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : watches.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('driftWatches.empty')}</p>
      ) : (
        <ul className="space-y-2">
          {watches.map((w) => {
            const tables = (() => {
              try { return (JSON.parse(w.last_summary_json || '{}').tables ?? []) as { table: string; missing_in_a: number; missing_in_b: number; differs: number }[] } catch { return [] }
            })()
            return (
              <li key={w.id} className={cn('rounded-md border border-border p-3', !w.enabled && 'opacity-60')}>
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-sm font-medium text-foreground">{w.name}</span>
                  <span className="text-xs text-muted-foreground">{dbName(w.database_a_id)} {t('driftView.vs')} {dbName(w.database_b_id)}</span>
                  <span className={cn('rounded px-1.5 py-0.5 text-[11px] font-semibold', STATUS_STYLE[w.last_status])}>
                    {t(`driftWatches.status_${w.last_status}`)}
                    {w.last_status === 'DRIFT' && ` · ${w.last_diff_count}`}
                  </span>
                  {!w.enabled && <span className="text-[11px] text-muted-foreground">{t('driftWatches.paused')}</span>}
                  <span className="ml-auto text-xs text-muted-foreground">
                    {describeInterval(w.interval_minutes, t)} · {w.last_run_at ? t('driftWatches.lastRun', { when: new Date(w.last_run_at).toLocaleString() }) : t('driftWatches.neverRun')}
                  </span>
                  {isEditor && (
                    <button onClick={() => run(w.id)} disabled={running === w.id} className="flex items-center gap-1 rounded-md border border-border px-2 py-0.5 text-xs hover:bg-muted disabled:opacity-50">
                      {running === w.id ? <Loader2 size={12} className="animate-spin" /> : <Play size={12} />} {t('driftWatches.runNow')}
                    </button>
                  )}
                  {isAdmin && (
                    <>
                      <button onClick={() => toggle(w)} className="text-xs text-muted-foreground hover:text-foreground">{w.enabled ? t('driftWatches.pause') : t('driftWatches.resume')}</button>
                      <button onClick={() => setPendingDelete(w)} className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-diff-delete" title={t('common.delete')} aria-label={t('common.delete')}><Trash2 size={14} /></button>
                    </>
                  )}
                </div>
                {w.last_status === 'ERROR' && w.last_error && <p className="mt-1.5 break-words text-xs text-diff-delete">{w.last_error}</p>}
                {w.last_status === 'DRIFT' && tables.length > 0 && (
                  <ul className="mt-1.5 space-y-0.5 text-xs text-muted-foreground">
                    {tables.map((tb) => (
                      <li key={tb.table}>
                        <span className="font-mono text-foreground">{tb.table}</span>: {t('driftWatches.tableSummary', { a: tb.missing_in_a, b: tb.missing_in_b, d: tb.differs })}
                      </li>
                    ))}
                  </ul>
                )}
              </li>
            )
          })}
        </ul>
      )}
      <ConfirmDialog
        open={pendingDelete !== null}
        danger
        title={t('driftWatches.deleteTitle')}
        message={t('driftWatches.deleteConfirm', { name: pendingDelete?.name ?? '' })}
        confirmLabel={t('common.delete')}
        onConfirm={() => pendingDelete && remove(pendingDelete)}
        onCancel={() => setPendingDelete(null)}
      />
    </section>
  )
}
