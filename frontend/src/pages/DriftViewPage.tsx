// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { GitCompare, Loader2 } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import ScheduledDriftChecks from '@/components/ScheduledDriftChecks'
import DatabaseSelect, { useDatabases } from '@/components/layout/DatabaseSelect'
import { driftApi, type TableDrift, type DriftRowDiff } from '@/api/drift'
import { parseValues, diffFields } from '@/lib/diffValues'
import { ApiError, useAuth } from '@/hooks/useAuth'
import { hasRole } from '@/lib/roles'
import { readableRowKey } from '@/lib/format'
import FieldList from '@/components/ui/FieldList'
import NoDatabase from '@/components/ui/NoDatabase'
import { cn } from '@/lib/utils'

const DRIFT_STYLES: Record<DriftRowDiff['ChangeType'], string> = {
  INSERT: 'bg-diff-insert-bg text-diff-insert',
  DELETE: 'bg-diff-delete-bg text-diff-delete',
  UPDATE: 'bg-diff-update-bg text-diff-update',
}

export default function DriftViewPage() {
  const { t } = useTranslation()
  const { databases, loading: databasesLoading, failed: databasesFailed } = useDatabases()
  const { user } = useAuth()
  const isEditor = hasRole(user, 'editor')
  const [dbA, setDbA] = useState('')
  const [dbB, setDbB] = useState('')
  const [results, setResults] = useState<{ a: string; b: string; tables: TableDrift[] } | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const nameOf = (id: string) => databases.find((d) => d.id === id)?.name ?? '?'

  async function handleCompare() {
    if (!dbA || !dbB) return
    setLoading(true)
    setError(null)
    setResults(null)
    try {
      const drift = await driftApi.compare(dbA, dbB)
      // The server answers in no fixed order: tables with differences first, then by name.
      const tables = [...(drift ?? [])].sort((x, y) => Number(!!y.Rows?.length || !!y.Error) - Number(!!x.Rows?.length || !!x.Error) || x.TableName.localeCompare(y.TableName))
      setResults({ a: nameOf(dbA), b: nameOf(dbB), tables })
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('driftView.comparisonFailed'))
    } finally {
      setLoading(false)
    }
  }

  return (
    <div>
      <PageHeader
        title={t('driftView.title')}
        description={t('driftView.description')}
        actions={isEditor &&
          <div className="flex items-center gap-2">
            <DatabaseSelect label={t('driftView.databaseA')} databases={databases} value={dbA} onChange={setDbA} />
            <span className="text-xs text-muted-foreground">{t('driftView.vs')}</span>
            <DatabaseSelect label={t('driftView.databaseB')} databases={databases} value={dbB} onChange={setDbB} />
            <button
              onClick={handleCompare}
              disabled={!dbA || !dbB || dbA === dbB || loading}
              className="flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              {loading ? <Loader2 size={14} className="animate-spin" /> : <GitCompare size={14} />}
              {t('driftView.compare')}
            </button>
          </div>
        }
      />

      <div className="px-4 py-4 md:px-8 md:py-6">
        {error && <p role="alert" className="mb-4 rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{error}</p>}

        {!isEditor ? (
          <p className="text-sm text-muted-foreground">{t('common.needsEditor')}</p>
        ) : !databasesLoading && databases.length === 0 ? (
          databasesFailed ? <p role="alert" className="text-sm text-diff-delete">{t('common.loadFailed')}</p> : <NoDatabase />
        ) : loading ? (
          <p role="status" className="text-sm text-muted-foreground">{t('common.loading')}</p>
        ) : !results ? (
          <p className="text-sm text-muted-foreground">{dbA && dbA === dbB ? t('driftView.sameDatabase') : t('driftView.pickPrompt')}</p>
        ) : results.tables.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t('driftView.noSharedTables')}</p>
        ) : (
          <div className="space-y-4">
            <p className="text-sm text-muted-foreground">{t('driftView.legend', { a: results.a, b: results.b })}</p>
            {results.tables.map((drift) => (
              <TableDriftCard key={drift.TableName} table={drift} a={results.a} b={results.b} />
            ))}
          </div>
        )}

        <ScheduledDriftChecks />
      </div>
    </div>
  )
}

function TableDriftCard({ table, a, b }: { table: TableDrift; a: string; b: string }) {
  const { t } = useTranslation()

  if (table.Error) {
    return (
      <div className="rounded-md border border-border bg-card p-3 text-sm">
        <span className="font-medium text-foreground">{table.TableName}</span>
        <span className="ml-2 text-diff-delete">{table.Error}</span>
      </div>
    )
  }

  if (table.OnlyMonitoredIn) {
    return (
      <div className="rounded-md border border-border bg-card p-3 text-sm">
        <span className="font-medium text-foreground">{table.TableName}</span>
        <span className="ml-2 text-muted-foreground">{t('driftView.onlyMonitoredIn', { side: table.OnlyMonitoredIn })}</span>
      </div>
    )
  }

  const rows = table.Rows ?? []

  return (
    <div className="rounded-md border border-border bg-card p-3">
      <div className="mb-2 flex items-center gap-2">
        <span className="text-sm font-medium text-foreground">{table.TableName}</span>
        <span className="text-xs text-muted-foreground">
          {rows.length === 0 ? t('driftView.identical') : t('driftView.differenceCount', { count: rows.length })}
        </span>
      </div>

      {rows.length > 0 && (
        <ul className="space-y-2">
          {rows.map((row, i) => (
            <DriftRowCard key={i} row={row} a={a} b={b} />
          ))}
        </ul>
      )}
    </div>
  )
}

function DriftRowCard({ row, a, b }: { row: DriftRowDiff; a: string; b: string }) {
  const { t } = useTranslation()
  const DRIFT_LABELS: Record<DriftRowDiff['ChangeType'], string> = {
    INSERT: t('driftView.missingIn', { name: a }),
    DELETE: t('driftView.missingIn', { name: b }),
    UPDATE: t('driftView.differs'),
  }
  const oldValues = parseValues(row.OldValuesJSON)
  const newValues = parseValues(row.NewValuesJSON)
  const rowKey = readableRowKey(row.RowKey)
  const changedFields = row.ChangeType === 'UPDATE' ? diffFields(oldValues, newValues) : null

  return (
    <li className="rounded-md border border-border p-2.5">
      <div className="mb-1.5 flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className={cn('rounded px-1.5 py-0.5 text-xs font-medium', DRIFT_STYLES[row.ChangeType])}>{DRIFT_LABELS[row.ChangeType]}</span>
        {rowKey && <span className="min-w-0 break-all text-xs font-medium text-foreground">{t('diffTimeline.row', { key: rowKey })}</span>}
      </div>
      {changedFields ? (
        <div className="text-xs">
          {changedFields.map((f) => (
            <div key={f.key} className="flex gap-2 py-0.5">
              <span className="w-28 shrink-0 break-words text-muted-foreground sm:w-40">{f.key}</span>
              <span className="flex min-w-0 flex-wrap gap-x-4">
                <span className="min-w-0 break-words text-diff-delete">A: {f.oldValue}</span>
                <span className="min-w-0 break-words text-diff-insert">B: {f.newValue}</span>
              </span>
            </div>
          ))}
        </div>
      ) : (
        <FieldList values={row.ChangeType === 'DELETE' ? oldValues : newValues} />
      )}
    </li>
  )
}
