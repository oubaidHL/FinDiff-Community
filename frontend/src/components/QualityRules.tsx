// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CheckCircle2, CircleHelp, Loader2, Play, Trash2, TriangleAlert, XCircle } from 'lucide-react'
import Modal from '@/components/ui/Modal'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import { databasesApi, type TableMetadata } from '@/api/databases'
import { parseBound, qualityApi, type QualityKind, type QualityRule } from '@/api/quality'
import { ApiError } from '@/api/client'
import { useAuth } from '@/hooks/useAuth'
import { hasRole } from '@/lib/roles'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from '@/components/dumps/ui'
import { cn } from '@/lib/utils'

const qn = (t: TableMetadata) => (t.SchemaName ? `${t.SchemaName}.${t.TableName}` : t.TableName)

function StatusBadge({ rule }: { rule: QualityRule }) {
  const { t } = useTranslation()
  const m = {
    PASS: { icon: <CheckCircle2 size={12} aria-hidden="true" />, cls: 'bg-diff-insert-bg text-diff-insert', label: t('quality.pass') },
    FAIL: { icon: <XCircle size={12} aria-hidden="true" />, cls: 'bg-diff-delete-bg text-diff-delete', label: t('quality.fail', { count: rule.last_count }) },
    ERROR: { icon: <TriangleAlert size={12} aria-hidden="true" />, cls: 'bg-diff-update-bg text-diff-update', label: t('quality.error') },
    PENDING: { icon: <CircleHelp size={12} aria-hidden="true" />, cls: 'bg-muted text-muted-foreground', label: t('quality.pending') },
  }[rule.last_status]
  return (
    <span className={cn('inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium', m.cls)} title={rule.last_error || undefined}>
      {m.icon}
      {m.label}
    </span>
  )
}

function describe(r: QualityRule, t: (k: string, o?: Record<string, unknown>) => string): string {
  if (r.kind === 'unique') return t('quality.descUnique', { cols: r.columns.join(', ') })
  if (r.kind === 'not_null') return t('quality.descNotNull', { col: r.columns[0] })
  const lo = r.min !== null ? `≥ ${r.min}` : ''
  const hi = r.max !== null ? `≤ ${r.max}` : ''
  return t('quality.descRange', { col: r.columns[0], bounds: [lo, hi].filter(Boolean).join(' ') })
}

// Read-only data-quality rules for the selected database, checked on demand.
export default function QualityRules({ databaseId }: { databaseId: string }) {
  const { t } = useTranslation()
  const { user } = useAuth()
  const canEdit = hasRole(user, 'editor')
  const [rules, setRules] = useState<QualityRule[]>([])
  const [running, setRunning] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [open, setOpen] = useState(false)
  const [remove, setRemove] = useState<QualityRule | null>(null)

  const [tables, setTables] = useState<TableMetadata[] | null>(null)
  const [table, setTable] = useState('')
  const [kind, setKind] = useState<QualityKind>('not_null')
  const [cols, setCols] = useState<string[]>([])
  const [minText, setMinText] = useState('')
  const [maxText, setMaxText] = useState('')
  const [busy, setBusy] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)

  const load = useCallback(() => {
    qualityApi.list(databaseId).then(setRules).catch(() => setError(t('quality.loadFailed')))
  }, [databaseId, t])
  useEffect(() => {
    setRules([])
    setError(null)
    load()
  }, [load])

  async function run() {
    setRunning(true)
    setError(null)
    try {
      setRules(await qualityApi.run(databaseId))
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('quality.runFailed'))
    } finally {
      setRunning(false)
    }
  }

  function openForm() {
    setTable('')
    setKind('not_null')
    setCols([])
    setMinText('')
    setMaxText('')
    setFormError(null)
    setOpen(true)
    if (!tables) databasesApi.scanMetadata(databaseId).then(setTables).catch(() => setFormError(t('quality.tablesFailed')))
  }
  useEffect(() => setTables(null), [databaseId])

  const tableMeta = tables?.find((x) => qn(x) === table)
  const min = parseBound(minText)
  const max = parseBound(maxText)
  const rangeOk = kind !== 'range' || (min !== undefined && max !== undefined && (min !== null || max !== null))
  const valid = !!table && cols.length > 0 && (kind === 'unique' || cols.length === 1) && rangeOk

  async function save() {
    setBusy(true)
    setFormError(null)
    try {
      await qualityApi.create(databaseId, { table, kind, columns: cols, min: kind === 'range' ? min : null, max: kind === 'range' ? max : null })
      setOpen(false)
      load()
    } catch (e) {
      setFormError(e instanceof ApiError ? e.message : t('quality.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="rounded-lg border border-border bg-card" aria-labelledby="quality-title">
      <div className="flex flex-wrap items-start justify-between gap-3 px-4 py-3">
        <div>
          <h2 id="quality-title" className="text-sm font-semibold text-foreground">
            {t('quality.title')}
          </h2>
          <p className="mt-1 max-w-2xl text-xs text-muted-foreground">{t('quality.description')}</p>
        </div>
        {canEdit && (
          <div className="flex gap-2">
            <button onClick={openForm} className={btnSecondary}>
              {t('quality.add')}
            </button>
            <button onClick={run} disabled={running || rules.length === 0} className={btnPrimary}>
              <span className="inline-flex items-center gap-1.5">
                {running ? <Loader2 size={13} className="animate-spin" aria-hidden="true" /> : <Play size={13} aria-hidden="true" />}
                {running ? t('quality.running') : t('quality.run')}
              </span>
            </button>
          </div>
        )}
      </div>
      <div className="px-4 pb-4">
        <ErrorNote message={error} />
        {rules.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t('quality.none')}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <caption className="sr-only">{t('quality.title')}</caption>
              <thead>
                <tr className="text-left text-xs text-muted-foreground">
                  <th scope="col" className="pb-2 font-medium">{t('quality.rule')}</th>
                  <th scope="col" className="pb-2 font-medium">{t('quality.result')}</th>
                  <th scope="col" className="pb-2 font-medium">{t('quality.lastRun')}</th>
                  {canEdit && <th scope="col" className="pb-2 text-right font-medium">{t('dumps.col.actions')}</th>}
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {rules.map((r) => (
                  <tr key={r.id} className={cn(!r.enabled && 'opacity-60')}>
                    <td className="py-2 pr-3">
                      <span className="font-medium text-foreground">{r.table}</span>
                      <span className="block text-xs text-muted-foreground">{describe(r, t)}</span>
                    </td>
                    <td className="py-2 pr-3">
                      <StatusBadge rule={r} />
                      {r.last_status === 'ERROR' && <p className="mt-1 max-w-xs truncate text-xs text-diff-delete" title={r.last_error}>{r.last_error}</p>}
                    </td>
                    <td className="whitespace-nowrap py-2 pr-3 text-xs text-muted-foreground">{r.last_run_at ? new Date(r.last_run_at).toLocaleString() : '—'}</td>
                    {canEdit && (
                      <td className="whitespace-nowrap py-2 text-right">
                        <button className="rounded-md px-2 py-1 text-xs font-medium text-muted-foreground hover:bg-muted hover:text-foreground" onClick={() => qualityApi.setEnabled(r.id, !r.enabled).then(load)}>
                          {r.enabled ? t('dumps.schedules.pause') : t('dumps.schedules.resume')}
                        </button>
                        <button className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground" aria-label={t('dumps.action.delete')} title={t('dumps.action.delete')} onClick={() => setRemove(r)}>
                          <Trash2 size={15} />
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t('quality.add')}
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
          <Field label={t('quality.kind')}>
            {(id) => (
              <select
                id={id}
                value={kind}
                onChange={(e) => {
                  setKind(e.target.value as QualityKind)
                  setCols([])
                }}
                className={inputClass}
              >
                <option value="not_null">{t('quality.kindNotNull')}</option>
                <option value="unique">{t('quality.kindUnique')}</option>
                <option value="range">{t('quality.kindRange')}</option>
              </select>
            )}
          </Field>
          <Field label={t('quality.table')}>
            {(id) => (
              <select
                id={id}
                value={table}
                onChange={(e) => {
                  setTable(e.target.value)
                  setCols([])
                }}
                className={inputClass}
              >
                <option value="" disabled>
                  {tables ? t('quality.pickTable') : t('common.loading')}
                </option>
                {(tables ?? []).map(qn).sort().map((n) => (
                  <option key={n} value={n}>
                    {n}
                  </option>
                ))}
              </select>
            )}
          </Field>
          {tableMeta &&
            (kind === 'unique' ? (
              <fieldset>
                <legend className="mb-1.5 text-xs font-medium text-muted-foreground">{t('quality.columnsUnique')}</legend>
                <div className="grid max-h-40 gap-1 overflow-auto sm:grid-cols-2">
                  {tableMeta.Columns.map((c) => (
                    <label key={c.ColumnName} className="flex items-center gap-2 text-sm">
                      <input type="checkbox" checked={cols.includes(c.ColumnName)} onChange={(e) => setCols(e.target.checked ? [...cols, c.ColumnName] : cols.filter((x) => x !== c.ColumnName))} />
                      {c.ColumnName}
                    </label>
                  ))}
                </div>
              </fieldset>
            ) : (
              <Field label={t('quality.column')}>
                {(id) => (
                  <select id={id} value={cols[0] ?? ''} onChange={(e) => setCols([e.target.value])} className={inputClass}>
                    <option value="" disabled>
                      {t('quality.pickColumn')}
                    </option>
                    {tableMeta.Columns.map((c) => (
                      <option key={c.ColumnName} value={c.ColumnName}>
                        {c.ColumnName} ({c.DataType})
                      </option>
                    ))}
                  </select>
                )}
              </Field>
            ))}
          {kind === 'range' && (
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('quality.min')} hint={t('quality.boundHint')}>
                {(id) => <input id={id} inputMode="decimal" value={minText} onChange={(e) => setMinText(e.target.value)} className={inputClass} />}
              </Field>
              <Field label={t('quality.max')} hint={t('quality.boundHint')}>
                {(id) => <input id={id} inputMode="decimal" value={maxText} onChange={(e) => setMaxText(e.target.value)} className={inputClass} />}
              </Field>
            </div>
          )}
          <ErrorNote message={formError} />
        </div>
      </Modal>
      <ConfirmDialog
        open={!!remove}
        danger
        title={t('quality.deleteTitle')}
        message={t('quality.deleteMessage')}
        confirmLabel={t('common.delete')}
        onConfirm={async () => {
          if (remove) await qualityApi.remove(remove.id).catch(() => undefined)
          setRemove(null)
          load()
        }}
        onCancel={() => setRemove(null)}
      />
    </section>
  )
}
