// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Gauge, Loader2, RefreshCw, Settings } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import DatabaseSelect, { useDatabases } from '@/components/layout/DatabaseSelect'
import { btnPrimary, btnSecondary, ErrorNote } from '@/components/dumps/ui'
import EmptyState from '@/components/ui/EmptyState'
import NoDatabase from '@/components/ui/NoDatabase'
import Gaps from '@/components/statistics/Gaps'
import Problems from '@/components/statistics/Problems'
import Runs from '@/components/statistics/Runs'
import SettingsDialog from '@/components/statistics/SettingsDialog'
import Tables from '@/components/statistics/Tables'
import { statisticsApi, type StatsView } from '@/api/statistics'
import { ApiError } from '@/api/client'
import { useAuth } from '@/hooks/useAuth'
import { useLatest } from '@/hooks/useLatest'
import { useRememberedDatabase } from '@/hooks/useRememberedDatabase'
import { hasRole } from '@/lib/roles'
import { cn } from '@/lib/utils'

export default function StatisticsPage() {
  const { t } = useTranslation()
  const { databases, loading: databasesLoading, failed: databasesFailed } = useDatabases()
  const { user } = useAuth()
  const canEdit = hasRole(user, 'editor')
  const [databaseId, setDatabaseId] = useRememberedDatabase(databases)
  const [view, setView] = useState<StatsView | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [checking, setChecking] = useState('') // the database that is being checked
  const [editing, setEditing] = useState(false)
  const begin = useLatest()

  const load = useCallback(async () => {
    if (!databaseId) return
    const isLatest = begin()
    try {
      const v = await statisticsApi.get(databaseId)
      if (isLatest()) setView(v)
    } catch {
      if (isLatest()) setError(t('common.loadFailed'))
    }
  }, [databaseId, begin, t])

  useEffect(() => {
    setView(null)
    setError(null)
    setEditing(false)
    load()
  }, [load])

  async function check() {
    const isLatest = begin()
    setChecking(databaseId)
    setError(null)
    try {
      const v = await statisticsApi.check(databaseId)
      if (isLatest()) setView(v)
    } catch (e) {
      if (isLatest()) {
        await load()
        setError(e instanceof ApiError ? e.message : t('statistics.checkFailed'))
      }
    } finally {
      setChecking('')
    }
  }

  const busy = checking === databaseId && !!databaseId
  const report = view?.report
  return (
    <div>
      <PageHeader
        title={t('statistics.title')}
        description={t('statistics.description')}
        actions={
          <div className="flex gap-2">
            <DatabaseSelect databases={databases} value={databaseId} onChange={setDatabaseId} />
            {canEdit && view && (
              <>
                <button onClick={() => setEditing(true)} className={cn(btnSecondary, 'inline-flex items-center gap-1.5')}>
                  <Settings size={13} aria-hidden="true" />
                  {t('statistics.settings')}
                </button>
                <button onClick={check} disabled={busy} className={cn(btnPrimary, 'inline-flex items-center gap-1.5')}>
                  {busy ? <Loader2 size={13} className="animate-spin" aria-hidden="true" /> : <RefreshCw size={13} aria-hidden="true" />}
                  {busy ? t('statistics.checking') : t('statistics.checkNow')}
                </button>
              </>
            )}
          </div>
        }
      />
      <div className="space-y-6 px-4 py-4 md:px-8 md:py-6">
        <ErrorNote message={error} />
        {!databasesLoading && databases.length === 0 ? (
          databasesFailed ? <ErrorNote message={t('common.loadFailed')} /> : <NoDatabase />
        ) : !view ? (
          !error && <p role="status" className="text-sm text-muted-foreground">{t('common.loading')}</p>
        ) : (
          <>
            {view.last_error && view.checked_at && !error && <ErrorNote message={t('statistics.lastError', { when: new Date(view.checked_at).toLocaleString(), error: view.last_error })} />}
            {(view.read_at || !view.settings.enabled) && (
              <p className="text-xs text-muted-foreground">
                {view.read_at && t('statistics.readAt', { when: new Date(view.read_at).toLocaleString() })} {!view.settings.enabled && t('statistics.switchedOff')}
              </p>
            )}
            {!report ? (
              <EmptyState icon={Gauge} title={t('statistics.notYet')} body={t('statistics.notYetBody')} />
            ) : (
              <>
                <Gaps gaps={report.gaps} />
                <Problems databaseId={databaseId} view={view} canEdit={canEdit} onChange={load} />
                <Tables key={databaseId} databaseId={databaseId} tables={report.tables} />
                <Runs key={`runs ${databaseId}`} engine={view.engine} report={report} />
                {report.settings.length > 0 && (
                  <section className="rounded-lg border border-border bg-card px-4 py-3" aria-labelledby="stats-settings">
                    <h2 id="stats-settings" className="text-sm font-semibold text-foreground">{t('statistics.dbSettings')}</h2>
                    <dl className="mt-2 space-y-1 text-sm">
                      {report.settings.map((s) => (
                        <div key={s.name} className="flex flex-wrap gap-x-3">
                          <dt className="break-all font-mono text-xs leading-5 text-muted-foreground">{s.name}</dt>
                          <dd className={cn('font-medium', s.problem ? 'text-diff-update' : 'text-foreground')}>{s.value}</dd>
                        </div>
                      ))}
                    </dl>
                  </section>
                )}
              </>
            )}
          </>
        )}
      </div>
      {editing && view && (
        <SettingsDialog
          databaseId={databaseId}
          name={databases.find((d) => d.id === databaseId)?.name ?? ''}
          engine={view.engine}
          settings={view.settings}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false)
            load()
          }}
        />
      )}
    </div>
  )
}
