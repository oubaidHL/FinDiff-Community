// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState, type FormEvent, type ReactNode, useId, isValidElement, cloneElement, type ReactElement } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useAuth } from '@/hooks/useAuth'
import { hasRole } from '@/lib/roles'
import { Plus, CheckCircle2, XCircle, Loader2, Search, Pencil, Trash2, ShieldCheck, Database, X } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import { databasesApi, type MonitoredDatabase, type TableMetadata, type ReadOnlyRoleSql } from '@/api/databases'
import { ApiError } from '@/hooks/useAuth'
import { cn } from '@/lib/utils'
import ConnectionFieldsForm from '@/components/databases/ConnectionFieldsForm'
import Modal from '@/components/ui/Modal'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import CodeBlock from '@/components/ui/CodeBlock'
import EmptyState from '@/components/ui/EmptyState'
import { setRememberedDatabaseId } from '@/lib/rememberedDatabase'
import { engineName, formatInterval } from '@/lib/format'
import { type Engine, type ConnectionFields, EMPTY_CONNECTION_FIELDS, DEFAULT_PORTS, hasConnectionInput, buildConnectionString } from '@/lib/connectionString'

const ENGINES: Engine[] = ['postgres', 'mysql', 'mariadb', 'mssql', 'oracle', 'sqlite']

type TestState = 'idle' | 'testing' | 'ok' | 'failed'

export default function DatabasesPage() {
  const { t, i18n } = useTranslation()
  const { user } = useAuth()
  const isAdmin = hasRole(user, 'admin')
  const isEditor = hasRole(user, 'editor')
  const [databases, setDatabases] = useState<MonitoredDatabase[]>([])
  const [loading, setLoading] = useState(true)
  const [showForm, setShowForm] = useState(false)
  const [testState, setTestState] = useState<Record<string, TestState>>({})
  const [scanResult, setScanResult] = useState<{ id: string; name: string; tables: TableMetadata[] } | null>(null)
  const [scanningId, setScanningId] = useState<string | null>(null)
  const [testErrors, setTestErrors] = useState<Record<string, string>>({})
  const [loadFailed, setLoadFailed] = useState(false)
  const [added, setAdded] = useState<{ id: string; name: string } | null>(null)
  const [editTarget, setEditTarget] = useState<MonitoredDatabase | null>(null)
  const [roleSqlTarget, setRoleSqlTarget] = useState<MonitoredDatabase | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<MonitoredDatabase | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)

  function refresh() {
    databasesApi
      .list()
      .then((list) => {
        setDatabases(list)
        setLoadFailed(false)
      })
      .catch(() => setLoadFailed(true))
      .finally(() => setLoading(false))
  }

  useEffect(refresh, [])

  async function handleTest(id: string) {
    setTestState((s) => ({ ...s, [id]: 'testing' }))
    try {
      await databasesApi.testConnection(id)
      setTestState((s) => ({ ...s, [id]: 'ok' }))
    } catch (err) {
      setTestState((s) => ({ ...s, [id]: 'failed' }))
      setTestErrors((s) => ({ ...s, [id]: err instanceof ApiError ? err.message : t('databases.testFailed') }))
    }
  }

  async function handleScan(d: MonitoredDatabase) {
    setActionError(null)
    setScanResult(null)
    setScanningId(d.id)
    try {
      setScanResult({ id: d.id, name: d.name, tables: await databasesApi.scanMetadata(d.id) })
    } catch (err) {
      setActionError(t('databases.scanFailed', { name: d.name, error: err instanceof ApiError ? err.message : t('login.genericError') }))
    } finally {
      setScanningId(null)
    }
  }

  async function handleDelete() {
    if (!deleteTarget) return
    setActionError(null)
    try {
      await databasesApi.remove(deleteTarget.id)
      setDeleteTarget(null)
      if (added?.id === deleteTarget.id) setAdded(null)
      if (scanResult?.id === deleteTarget.id) setScanResult(null)
      refresh()
    } catch (err) {
      setActionError(err instanceof ApiError ? err.message : t('databases.deleteFailed'))
      setDeleteTarget(null)
    }
  }

  return (
    <div>
      <PageHeader
        title={t('databases.title')}
        description={t('databases.description')}
        actions={
          isAdmin ? (
            <button
              onClick={() => setShowForm(true)}
              className="flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90"
            >
              <Plus size={15} /> {t('databases.addDatabase')}
            </button>
          ) : undefined
        }
      />

      <div className="px-4 py-4 md:px-8 md:py-6">
        {showForm && (
          <DatabaseForm
            onCancel={() => setShowForm(false)}
            onCreated={(db) => {
              setShowForm(false)
              setAdded(db)
              setRememberedDatabaseId(db.id) // the next pages open on it
              refresh()
            }}
          />
        )}

        {added && (
          <div role="status" className="mb-4 flex flex-wrap items-center gap-x-4 gap-y-2 rounded-md border border-primary/30 bg-primary/5 px-4 py-3 text-sm">
            <CheckCircle2 size={16} className="shrink-0 text-primary" aria-hidden="true" />
            <span className="min-w-0 flex-1 basis-60 text-foreground">{t('databases.addedNext', { name: added.name })}</span>
            <Link to="/schema-manager" className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90">
              {t('databases.chooseTables')}
            </Link>
            <button onClick={() => setAdded(null)} aria-label={t('common.close')} title={t('common.close')} className={iconBtn}>
              <X size={15} />
            </button>
          </div>
        )}

        {actionError && <p role="alert" className="mb-4 break-words rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{actionError}</p>}

        {loading ? (
          <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
        ) : loadFailed ? (
          <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{t('databases.loadFailed')}</p>
        ) : databases.length === 0 ? (
          !showForm && (
            <EmptyState icon={Database} title={t('databases.emptyTitle')} body={isAdmin ? t('databases.emptyBody') : t('databases.emptyBodyViewer')}>
              {isAdmin && (
                <button onClick={() => setShowForm(true)} className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90">
                  {t('databases.addFirst')}
                </button>
              )}
            </EmptyState>
          )
        ) : (
          <div className="relative overflow-hidden rounded-md border border-border">
            <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="bg-muted text-left text-xs uppercase tracking-wide text-muted-foreground">
                <tr>
                  <th className="px-4 py-2.5 font-medium">{t('databases.name')}</th>
                  <th className="hidden px-4 py-2.5 font-medium md:table-cell">{t('databases.engine')}</th>
                  <th className="hidden px-4 py-2.5 font-medium md:table-cell">{t('databases.snapshotEvery')}</th>
                  <th className="px-4 py-2.5 font-medium">{t('databases.connection')}</th>
                  <th className="px-4 py-2.5 font-medium"><span className="sr-only">{t('databases.actions')}</span></th>
                </tr>
              </thead>
              <tbody>
                {databases.map((d) => (
                  <tr key={d.id} className={cn('border-t border-border', !d.is_active && 'opacity-50')}>
                    <td className="px-4 py-3 font-medium text-foreground">
                      {d.name}
                      {!d.is_active && <span className="ml-2 text-xs font-normal text-muted-foreground">({t('databases.paused')})</span>}
                      <span className="block text-xs font-normal text-muted-foreground md:hidden">
                        {engineName(d.engine_type)} · {formatInterval(d.snapshot_interval_seconds, i18n.language)}
                      </span>
                    </td>
                    <td className="hidden px-4 py-3 text-muted-foreground md:table-cell">{engineName(d.engine_type)}</td>
                    <td className="hidden px-4 py-3 text-muted-foreground md:table-cell">{formatInterval(d.snapshot_interval_seconds, i18n.language)}</td>
                    <td className="px-4 py-3">
                      <TestStatusBadge state={testState[d.id] ?? 'idle'} />
                      {testState[d.id] === 'failed' && <p className="mt-1 max-w-xs break-words text-xs text-diff-delete">{testErrors[d.id]}</p>}
                    </td>
                    <td className="px-4 py-3">
                      <div className="flex flex-wrap items-center justify-end gap-x-1 gap-y-1">
                      {isEditor && (
                        <>
                          <button onClick={() => handleTest(d.id)} disabled={testState[d.id] === 'testing'} className={textBtn}>
                            {t('databases.testConnection')}
                          </button>
                          <button onClick={() => handleScan(d)} disabled={scanningId !== null} className={textBtn}>
                            {scanningId === d.id && <Loader2 size={12} className="animate-spin" aria-hidden="true" />}
                            {t('databases.scanMetadata')}
                          </button>
                        </>
                      )}
                      <button
                        onClick={() => setRoleSqlTarget(d)}
                        className={iconBtn}
                        aria-label={t('databases.readOnlyRoleSql')}
                        title={t('databases.readOnlyRoleSql')}
                      >
                        <ShieldCheck size={14} />
                      </button>
                      {isAdmin && (
                        <>
                          <button onClick={() => setEditTarget(d)} className={iconBtn} aria-label={t('databases.modify')} title={t('databases.modify')}>
                            <Pencil size={14} />
                          </button>
                          <button onClick={() => setDeleteTarget(d)} className={cn(iconBtn, 'hover:text-diff-delete')} aria-label={t('common.delete')} title={t('common.delete')}>
                            <Trash2 size={14} />
                          </button>
                        </>
                      )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
</div>
          </div>
        )}

        {scanResult && (
          <div className="mt-6 rounded-md border border-border">
            <div className="flex items-center gap-2 border-b border-border bg-muted px-4 py-2.5 text-sm font-medium">
              <Search size={14} /> {t('databases.tablesIn', { name: scanResult.name, count: scanResult.tables.length })}
            </div>
            <div className="max-h-80 overflow-y-auto p-4">
              {scanResult.tables.length === 0 ? (
                <p className="text-sm text-muted-foreground">{t('databases.noTablesFound')}</p>
              ) : (
                <ul className="space-y-3">
                  {scanResult.tables.map((tbl) => (
                    <li key={`${tbl.SchemaName}.${tbl.TableName}`}>
                      <p className="text-sm font-medium text-foreground">
                        {tbl.SchemaName ? `${tbl.SchemaName}.` : ''}
                        {tbl.TableName}
                      </p>
                      <p className="text-xs text-muted-foreground">{tbl.Columns.map((c) => c.ColumnName).join(', ')}</p>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </div>
        )}
      </div>

      {roleSqlTarget && <RoleSqlModal database={roleSqlTarget} onClose={() => setRoleSqlTarget(null)} />}

      {editTarget && (
        <EditDatabaseModal
          database={editTarget}
          onClose={() => setEditTarget(null)}
          onSaved={() => {
            setEditTarget(null)
            refresh()
          }}
        />
      )}

      <ConfirmDialog
        open={deleteTarget !== null}
        title={t('databases.deleteTitle')}
        message={deleteTarget ? t('databases.deleteConfirm', { name: deleteTarget.name }) : ''}
        danger
        confirmLabel={t('common.delete')}
        onConfirm={handleDelete}
        onCancel={() => setDeleteTarget(null)}
      />
    </div>
  )
}

function TestStatusBadge({ state }: { state: TestState }) {
  const { t } = useTranslation()
  if (state === 'testing') return <span className="inline-flex items-center gap-1 text-xs text-muted-foreground"><Loader2 size={13} className="animate-spin" /> {t('databases.testing')}</span>
  if (state === 'ok') return <span className="inline-flex items-center gap-1 text-xs text-diff-insert"><CheckCircle2 size={13} /> {t('databases.connected')}</span>
  if (state === 'failed') return <span className="inline-flex items-center gap-1 text-xs text-diff-delete"><XCircle size={13} /> {t('databases.failed')}</span>
  return <span className="text-xs text-muted-foreground">{t('databases.notTested')}</span>
}

function DatabaseForm({ onCreated, onCancel }: { onCreated: (db: { id: string; name: string }) => void; onCancel: () => void }) {
  const { t } = useTranslation()
  const [name, setName] = useState('')
  const [engineType, setEngineType] = useState<Engine>(ENGINES[0])
  const [fields, setFields] = useState<ConnectionFields>({ ...EMPTY_CONNECTION_FIELDS, port: DEFAULT_PORTS[ENGINES[0]] ?? '' })
  const [intervalSeconds, setIntervalSeconds] = useState(900)
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)

  function handleEngineChange(engine: Engine) {
    setEngineType(engine)
    setFields((f) => ({ ...f, port: DEFAULT_PORTS[engine] ?? '' }))
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    setError(null)
    if (!hasConnectionInput(engineType, fields)) {
      setError(t('databases.connectionRequired'))
      return
    }
    setSubmitting(true)
    try {
      const { id } = await databasesApi.create({
        name,
        engine_type: engineType,
        connection_string: buildConnectionString(engineType, fields),
        snapshot_interval_seconds: intervalSeconds,
      })
      onCreated({ id, name })
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('databases.addFailed'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <form onSubmit={handleSubmit} aria-labelledby="add-database-title" className="mb-6 rounded-md border border-border bg-card p-5">
      <h2 id="add-database-title" className="mb-4 text-sm font-semibold text-foreground">{t('databases.addTitle')}</h2>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <Field label={t('databases.name')}>
          <input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder={t('databases.namePlaceholder')} required className={inputClass} />
        </Field>
        <Field label={t('databases.engine')}>
          <select value={engineType} onChange={(e) => handleEngineChange(e.target.value as Engine)} className={inputClass}>
            {ENGINES.map((e) => (
              <option key={e} value={e}>
                {engineName(e)}
              </option>
            ))}
          </select>
        </Field>

        <ConnectionFieldsForm engine={engineType} fields={fields} onChange={(patch) => setFields((f) => ({ ...f, ...patch }))} />

        <Field label={t('databases.snapshotIntervalSeconds')}>
          <input
            type="number"
            min={60}
            value={intervalSeconds}
            onChange={(e) => setIntervalSeconds(Number(e.target.value))}
            className={inputClass}
          />
        </Field>
        <IntervalHint seconds={intervalSeconds} />
      </div>

      {error && <p role="alert" className="mt-3 rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{error}</p>}

      <div className="mt-4 flex gap-2">
      <button
        type="submit"
        disabled={submitting}
        className={cn(
          'rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground',
          submitting ? 'opacity-60' : 'hover:opacity-90',
        )}
      >
        {submitting ? t('databases.adding') : t('databases.addDatabase')}
      </button>
      <button type="button" onClick={onCancel} className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted">
        {t('common.cancel')}
      </button>
      </div>
    </form>
  )
}

function RoleSqlModal({ database, onClose }: { database: MonitoredDatabase; onClose: () => void }) {
  const { t } = useTranslation()
  const [scope, setScope] = useState<'monitored' | 'all'>('monitored')
  const [result, setResult] = useState<ReadOnlyRoleSql | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let alive = true // the SQL shown must be the one for the chosen scope
    setLoading(true)
    setError(null)
    databasesApi
      .readOnlyRoleSql(database.id, scope)
      .then((r) => alive && setResult(r))
      .catch((err) => {
        if (!alive) return
        setResult(null)
        if (err instanceof ApiError && err.status === 400) {
          setError(t('databases.readOnlyRoleNoTables'))
        } else {
          setError(t('databases.readOnlyRoleLoadFailed'))
        }
      })
      .finally(() => alive && setLoading(false))
    return () => {
      alive = false
    }
  }, [database.id, scope, t])

  return (
    <Modal open onClose={onClose} title={t('databases.readOnlyRoleSqlTitle', { name: database.name })} width="max-w-2xl">
      <p className="mb-3 text-sm text-muted-foreground">{t('databases.readOnlyRoleSqlIntro')}</p>

      <div className="mb-3 flex gap-4 text-sm text-foreground">
        <label className="flex items-center gap-1.5">
          <input type="radio" checked={scope === 'monitored'} onChange={() => setScope('monitored')} />
          {t('databases.readOnlyRoleScopeMonitored')}
        </label>
        <label className="flex items-center gap-1.5">
          <input type="radio" checked={scope === 'all'} onChange={() => setScope('all')} />
          {t('databases.readOnlyRoleScopeAll')}
        </label>
      </div>

      {loading ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : error ? (
        <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{error}</p>
      ) : result?.note ? (
        <p className="rounded-md border border-border bg-muted px-3 py-2 text-sm text-foreground">{result.note}</p>
      ) : (
        result?.sql && <CodeBlock code={result.sql} language="sql" />
      )}
    </Modal>
  )
}

function EditDatabaseModal({ database, onClose, onSaved }: { database: MonitoredDatabase; onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation()
  const engine = database.engine_type as Engine
  const [name, setName] = useState(database.name)
  const [intervalSeconds, setIntervalSeconds] = useState(database.snapshot_interval_seconds)
  const [isActive, setIsActive] = useState(database.is_active)
  const [changeConnection, setChangeConnection] = useState(false)
  const [fields, setFields] = useState<ConnectionFields>({ ...EMPTY_CONNECTION_FIELDS, port: DEFAULT_PORTS[engine] ?? '' })
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)

  async function handleSubmit() {
    setError(null)
    if (changeConnection && !hasConnectionInput(engine, fields)) {
      setError(t('databases.connectionRequired'))
      return
    }
    setSubmitting(true)
    try {
      await databasesApi.update(database.id, {
        name,
        snapshot_interval_seconds: intervalSeconds,
        is_active: isActive,
        connection_string: changeConnection ? buildConnectionString(engine, fields) : undefined,
      })
      onSaved()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('databases.updateFailed'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      title={t('databases.modifyTitle', { name: database.name })}
      width="max-w-lg"
      footer={
        <>
          <button onClick={onClose} className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted">
            {t('common.cancel')}
          </button>
          <button
            onClick={handleSubmit}
            disabled={submitting}
            className={cn('rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground', submitting ? 'opacity-60' : 'hover:opacity-90')}
          >
            {submitting ? t('common.saving') : t('common.save')}
          </button>
        </>
      }
    >
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <Field label={t('databases.name')}>
          <input value={name} onChange={(e) => setName(e.target.value)} required className={inputClass} />
        </Field>
        <Field label={t('databases.snapshotIntervalSeconds')}>
          <input type="number" min={60} value={intervalSeconds} onChange={(e) => setIntervalSeconds(Number(e.target.value))} className={inputClass} />
        </Field>
        <IntervalHint seconds={intervalSeconds} />
      </div>

      <label className="mt-3 flex items-center gap-2 text-sm text-foreground">
        <input type="checkbox" checked={isActive} onChange={(e) => setIsActive(e.target.checked)} />
        {t('databases.activeLabel')}
      </label>

      <div className="mt-4 border-t border-border pt-3">
        <label className="flex items-center gap-2 text-sm text-foreground">
          <input type="checkbox" checked={changeConnection} onChange={(e) => setChangeConnection(e.target.checked)} />
          {t('databases.changeConnection')}
        </label>
        <p className="mt-1 text-xs text-muted-foreground">{t('databases.changeConnectionHint')}</p>

        {changeConnection && (
          <div className="mt-3 grid grid-cols-1 sm:grid-cols-2 gap-4">
            <ConnectionFieldsForm engine={engine} fields={fields} onChange={(patch) => setFields((f) => ({ ...f, ...patch }))} />
          </div>
        )}
      </div>

      {error && <p role="alert" className="mt-3 rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{error}</p>}
    </Modal>
  )
}

// "900 seconds" means little at a glance: say it in words under the field.
function IntervalHint({ seconds }: { seconds: number }) {
  const { t, i18n } = useTranslation()
  if (!Number.isFinite(seconds) || seconds < 60) return null
  return <p className="self-end pb-2 text-xs text-muted-foreground">{t('databases.intervalHint', { interval: formatInterval(seconds, i18n.language) })}</p>
}

const iconBtn = 'rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground'
const textBtn = 'inline-flex items-center gap-1 whitespace-nowrap rounded-md px-2 py-1 text-xs font-medium text-primary hover:bg-muted disabled:opacity-50'
const inputClass = 'w-full rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2'

// Links the visible label to its control (clicking the label focuses the field
// and screen readers announce it). Only a single native control child is given
// the id; anything else is rendered as before.
function Field({ label, children, full }: { label: string; children: ReactNode; full?: boolean }) {
  const id = useId()
  const control = isValidElement(children) && typeof children.type === 'string' && ['input', 'select', 'textarea'].includes(children.type)
  return (
    <div className={full ? 'sm:col-span-2' : undefined}>
      <label htmlFor={control ? id : undefined} className="mb-1.5 block text-xs font-medium text-muted-foreground">{label}</label>
      {control ? cloneElement(children as ReactElement<{ id?: string }>, { id }) : children}
    </div>
  )
}
