// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ShieldAlert, ScanSearch, PackageX, Loader2, RefreshCw, CheckCircle2, HelpCircle, Gauge } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import DatabaseSelect, { useDatabases } from '@/components/layout/DatabaseSelect'
import { useRememberedDatabase } from '@/hooks/useRememberedDatabase'
import { healthApi, type CoverageFinding, type IntegrityIssue, type InvalidObjectsResult } from '@/api/health'
import { databasesApi, type TableScanFootprint } from '@/api/databases'
import { rowsPerRun, shouldSuggestIncremental, sortByCost } from '@/lib/scanAdvice'
import { ApiError } from '@/api/client'
import { useAuth } from '@/hooks/useAuth'
import { useLatest } from '@/hooks/useLatest'
import { hasRole } from '@/lib/roles'
import NoDatabase from '@/components/ui/NoDatabase'
import QualityRules from '@/components/QualityRules'

export default function DataIntegrityPage() {
  const { t } = useTranslation()
  const { databases, loading: databasesLoading, failed: databasesFailed } = useDatabases()
  const { user } = useAuth()
  const isEditor = hasRole(user, 'editor') // the live checks query the database: the server refuses them to viewers
  const [databaseId, setDatabaseId] = useRememberedDatabase(databases)

  const [issues, setIssues] = useState<IntegrityIssue[] | null>(null)
  const [issuesLoading, setIssuesLoading] = useState(false)
  const [issuesError, setIssuesError] = useState<string | null>(null)

  const [coverage, setCoverage] = useState<CoverageFinding[] | null>(null)
  const [coverageLoading, setCoverageLoading] = useState(false)
  const [coverageError, setCoverageError] = useState<string | null>(null)

  const [invalidObjects, setInvalidObjects] = useState<InvalidObjectsResult | null>(null)
  const [objectsLoading, setObjectsLoading] = useState(false)
  const [objectsError, setObjectsError] = useState<string | null>(null)

  const [footprint, setFootprint] = useState<TableScanFootprint[] | null>(null)
  const [footprintLoading, setFootprintLoading] = useState(false)
  const [footprintError, setFootprintError] = useState<string | null>(null)

  // Each check keeps only its newest answer: a slow one for the database chosen before must not show here.
  const beginIssues = useLatest()
  const beginCoverage = useLatest()
  const beginInvalidObjects = useLatest()
  const beginFootprint = useLatest()

  useEffect(() => {
    if (!databaseId) return
    setIssues(null)
    setInvalidObjects(null)
    setFootprint(null)
    setCoverage(null)
    if (isEditor) {
      runIntegrityCheck(databaseId)
      runCoverageCheck(databaseId)
      runInvalidObjectsCheck(databaseId)
    }
    runFootprintCheck(databaseId)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [databaseId, isEditor])

  function runIntegrityCheck(dbId: string) {
    const isLatest = beginIssues()
    setIssuesLoading(true)
    setIssuesError(null)
    healthApi
      .checkIntegrity(dbId)
      .then((r) => isLatest() && setIssues(r))
      .catch((err) => isLatest() && setIssuesError(err instanceof ApiError ? err.message : t('dataIntegrity.checkFailed')))
      .finally(() => isLatest() && setIssuesLoading(false))
  }

  function runCoverageCheck(dbId: string) {
    const isLatest = beginCoverage()
    setCoverageLoading(true)
    setCoverageError(null)
    healthApi
      .checkCoverage(dbId)
      .then((r) => isLatest() && setCoverage(r))
      .catch((err) => isLatest() && setCoverageError(err instanceof ApiError ? err.message : t('dataIntegrity.checkFailed')))
      .finally(() => isLatest() && setCoverageLoading(false))
  }

  function runInvalidObjectsCheck(dbId: string) {
    const isLatest = beginInvalidObjects()
    setObjectsLoading(true)
    setObjectsError(null)
    healthApi
      .checkInvalidObjects(dbId)
      .then((r) => isLatest() && setInvalidObjects(r))
      .catch((err) => isLatest() && setObjectsError(err instanceof ApiError ? err.message : t('dataIntegrity.checkFailed')))
      .finally(() => isLatest() && setObjectsLoading(false))
  }

  function runFootprintCheck(dbId: string) {
    const isLatest = beginFootprint()
    setFootprintLoading(true)
    setFootprintError(null)
    databasesApi
      .scanFootprint(dbId, 7)
      .then((r) => isLatest() && setFootprint(r))
      .catch((err) => isLatest() && setFootprintError(err instanceof ApiError ? err.message : t('dataIntegrity.checkFailed')))
      .finally(() => isLatest() && setFootprintLoading(false))
  }

  return (
    <div>
      <PageHeader
        title={t('dataIntegrity.title')}
        description={t('dataIntegrity.description')}
        actions={<DatabaseSelect databases={databases} value={databaseId} onChange={setDatabaseId} />}
      />

      <div className="space-y-6 px-4 py-4 md:px-8 md:py-6">
        {!databasesLoading && databases.length === 0 ? (
          databasesFailed ? <p role="alert" className="text-sm text-diff-delete">{t('common.loadFailed')}</p> : <NoDatabase />
        ) : !databaseId ? (
          <p className="text-sm text-muted-foreground">{t('dataIntegrity.pickDatabase')}</p>
        ) : (
          <>
            {!isEditor && <p className="text-sm text-muted-foreground">{t('common.needsEditor')}</p>}
            {isEditor && (
            <section className="rounded-lg border border-border bg-card">
              <SectionHeader
                icon={ShieldAlert}
                title={t('dataIntegrity.referentialTitle')}
                description={t('dataIntegrity.referentialDescription')}
                onRefresh={() => runIntegrityCheck(databaseId)}
                loading={issuesLoading}
              />
              <div className="px-4 py-4">
                {issuesLoading ? (
                  <LoadingRow />
                ) : issuesError ? (
                  <ErrorRow message={issuesError} />
                ) : issues && issues.length > 0 ? (
                  <div className="overflow-x-auto" tabIndex={0} role="group" aria-label={t('dataIntegrity.referentialTitle')}>
                  <table className="w-full text-sm">
                    <thead>
                      <tr className="text-left text-xs text-muted-foreground">
                        <th className="pb-2 font-medium">{t('dataIntegrity.column.fromTable')}</th>
                        <th className="pb-2 font-medium">{t('dataIntegrity.column.toTable')}</th>
                        <th className="pb-2 font-medium text-right">{t('dataIntegrity.column.orphanedRows')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border">
                      {issues.map((issue, i) => (
                        <tr key={i}>
                          <td className="py-2 pr-4">
                            <span className="font-medium text-foreground">{issue.FromTable}</span>
                            <span className="text-muted-foreground">.{issue.FromColumn}</span>
                          </td>
                          <td className="py-2 pr-4">
                            <span className="font-medium text-foreground">{issue.ToTable}</span>
                            <span className="text-muted-foreground">.{issue.ToColumn}</span>
                          </td>
                          <td className="py-2 text-right font-medium text-diff-delete">{issue.OrphanedRows}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
</div>
                ) : (
                  <CleanRow message={t('dataIntegrity.noOrphans')} />
                )}
              </div>
            </section>
            )}

            <QualityRules key={databaseId} databaseId={databaseId} />

            {isEditor && (
            <>
            <section className="rounded-lg border border-border bg-card">
              <SectionHeader
                icon={ScanSearch}
                title={t('dataIntegrity.coverageTitle')}
                description={t('dataIntegrity.coverageDescription')}
                onRefresh={() => runCoverageCheck(databaseId)}
                loading={coverageLoading}
              />
              <div className="px-4 py-4">
                {coverageLoading ? (
                  <LoadingRow />
                ) : coverageError ? (
                  <ErrorRow message={coverageError} />
                ) : coverage && coverage.length > 0 ? (
                  <ul className="divide-y divide-border text-sm">
                    {coverage.map((f, i) => (
                      <li key={i} className="py-2">
                        <span className="font-medium text-foreground">{f.Table}</span>
                        <span className="text-muted-foreground">
                          {' — '}
                          {f.Kind === 'no_primary_key'
                            ? t('dataIntegrity.coverage.noPrimaryKey')
                            : t('dataIntegrity.coverage.unmonitoredParent', { detail: f.Detail, parent: f.Other })}
                        </span>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <CleanRow message={t('dataIntegrity.coverageClean')} />
                )}
              </div>
            </section>

            <section className="rounded-lg border border-border bg-card">
              <SectionHeader
                icon={PackageX}
                title={t('dataIntegrity.invalidObjectsTitle')}
                description={t('dataIntegrity.invalidObjectsDescription')}
                onRefresh={() => runInvalidObjectsCheck(databaseId)}
                loading={objectsLoading}
              />
              <div className="px-4 py-4">
                {objectsLoading ? (
                  <LoadingRow />
                ) : objectsError ? (
                  <ErrorRow message={objectsError} />
                ) : invalidObjects && !invalidObjects.Supported ? (
                  <div className="flex items-center gap-2 rounded-md bg-muted px-3 py-2 text-sm text-muted-foreground">
                    <HelpCircle size={14} className="shrink-0" />
                    {t('dataIntegrity.notSupported')}
                  </div>
                ) : invalidObjects?.Objects && invalidObjects.Objects.length > 0 ? (
                  <div className="overflow-x-auto" tabIndex={0} role="group" aria-label={t('dataIntegrity.invalidObjectsTitle')}>
                  <table className="w-full text-sm">
                    <thead>
                      <tr className="text-left text-xs text-muted-foreground">
                        <th className="pb-2 font-medium">{t('dataIntegrity.column.owner')}</th>
                        <th className="pb-2 font-medium">{t('dataIntegrity.column.objectName')}</th>
                        <th className="pb-2 font-medium">{t('dataIntegrity.column.objectType')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border">
                      {invalidObjects.Objects.map((obj, i) => (
                        <tr key={i}>
                          <td className="py-2 pr-4 text-muted-foreground">{obj.Owner}</td>
                          <td className="py-2 pr-4 font-medium text-foreground">{obj.ObjectName}</td>
                          <td className="py-2 text-diff-update">{obj.ObjectType}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
</div>
                ) : (
                  <CleanRow message={t('dataIntegrity.noInvalidObjects')} />
                )}
              </div>
            </section>

            </>
            )}

            <section className="rounded-lg border border-border bg-card">
              <SectionHeader
                icon={Gauge}
                title={t('dataIntegrity.footprintTitle')}
                description={t('dataIntegrity.footprintDescription')}
                onRefresh={() => runFootprintCheck(databaseId)}
                loading={footprintLoading}
              />
              <div className="px-4 py-4">
                {footprintLoading ? (
                  <LoadingRow />
                ) : footprintError ? (
                  <ErrorRow message={footprintError} />
                ) : footprint && footprint.length > 0 ? (
                  <div className="overflow-x-auto" tabIndex={0} role="group" aria-label={t('dataIntegrity.footprintTitle')}>
                  <table className="w-full text-sm">
                    <thead>
                      <tr className="text-left text-xs text-muted-foreground">
                        <th className="pb-2 font-medium">{t('dataIntegrity.column.table')}</th>
                        <th className="pb-2 font-medium">{t('dataIntegrity.column.strategy')}</th>
                        <th className="pb-2 font-medium text-right">{t('dataIntegrity.column.runs')}</th>
                        <th className="pb-2 font-medium text-right">{t('dataIntegrity.column.avgDuration')}</th>
                        <th className="pb-2 font-medium text-right">{t('dataIntegrity.column.lastDuration')}</th>
                        <th className="pb-2 font-medium text-right">{t('dataIntegrity.column.rowsPerRun')}</th>
                        <th className="pb-2 font-medium text-right">{t('dataIntegrity.column.rowsScanned')}</th>
                        <th className="pb-2 font-medium text-right">{t('dataIntegrity.column.lastRun')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border">
                      {sortByCost(footprint).map((f) => (
                        <tr key={f.table_name}>
                          <td className="py-2 pr-4 font-medium text-foreground">
                            {f.table_name}
                            {f.last_error && (
                              <div className="mt-0.5 max-w-xs truncate text-xs font-normal text-diff-delete" title={f.last_error}>
                                {t('dataIntegrity.lastError', { error: f.last_error })}
                              </div>
                            )}
                            {shouldSuggestIncremental(f) && (
                              <div className="mt-0.5 text-xs font-normal text-diff-update">{t('dataIntegrity.tuneHint')}</div>
                            )}
                          </td>
                          <td className="py-2 pr-4 text-muted-foreground">{f.strategy || t('dataIntegrity.strategyFull')}</td>
                          <td className="py-2 text-right text-muted-foreground">{f.run_count}</td>
                          <td className="py-2 text-right text-muted-foreground">{f.avg_duration_ms}ms</td>
                          <td className="py-2 text-right text-muted-foreground">{f.last_duration_ms}ms</td>
                          <td className="py-2 text-right text-muted-foreground">{rowsPerRun(f).toLocaleString()}</td>
                          <td className="py-2 text-right text-muted-foreground">{f.total_rows_scanned.toLocaleString()}</td>
                          <td className="py-2 text-right text-xs text-muted-foreground">{new Date(f.last_run_at).toLocaleString()}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
</div>
                ) : (
                  <p className="text-sm text-muted-foreground">{t('dataIntegrity.noFootprint')}</p>
                )}
              </div>
            </section>
          </>
        )}
      </div>
    </div>
  )
}

function SectionHeader({
  icon: Icon,
  title,
  description,
  onRefresh,
  loading,
}: {
  icon: typeof ShieldAlert
  title: string
  description: string
  onRefresh: () => void
  loading: boolean
}) {
  const { t } = useTranslation()
  return (
    <div className="flex items-start justify-between gap-4 border-b border-border px-4 py-3">
      <div className="flex items-start gap-2.5">
        <Icon size={16} className="mt-0.5 shrink-0 text-primary" />
        <div>
          <h2 className="text-sm font-semibold text-foreground">{title}</h2>
          <p className="mt-0.5 text-xs text-muted-foreground">{description}</p>
        </div>
      </div>
      <button
        onClick={onRefresh}
        aria-label={t('common.refresh')}
        title={t('common.refresh')}
        disabled={loading}
        className="flex shrink-0 items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs font-medium text-muted-foreground hover:bg-muted disabled:opacity-50"
      >
        {loading ? <Loader2 size={12} className="animate-spin" /> : <RefreshCw size={12} />}
      </button>
    </div>
  )
}

function LoadingRow() {
  const { t } = useTranslation()
  return <p role="status" className="text-sm text-muted-foreground">{t('common.loading')}</p>
}

function ErrorRow({ message }: { message: string }) {
  return <p role="alert" className="break-words text-sm text-diff-delete">{message}</p>
}

function CleanRow({ message }: { message: string }) {
  return (
    <div className="flex items-center gap-2 rounded-md bg-diff-insert-bg px-3 py-2 text-sm text-diff-insert">
      <CheckCircle2 size={14} className="shrink-0" />
      {message}
    </div>
  )
}
