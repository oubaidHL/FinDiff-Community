// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Activity, AlertTriangle, ArrowDownRight, ArrowUpRight, CheckCircle2, Database, FileDown, GitCompareArrows, HardDriveUpload, Clock, Info, PauseCircle, RefreshCw, ShieldCheck, XCircle } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import DiffActivityChart from '@/components/dashboard/DiffActivityChart'
import Sparkline from '@/components/dashboard/Sparkline'
import { dashboardApi, type DashAttention, type Dashboard } from '@/api/dashboard'
import { systemEventsApi, type AppEvent } from '@/api/systemEvents'
import { combineDaily, dayTotal, healthOf, timeAgo, trendPercent, type HealthState } from '@/lib/dashboardUtils'
import { formatBytes } from '@/lib/dumpUtils'
import { engineName, readableRowKey } from '@/lib/format'
import { useAuth } from '@/hooks/useAuth'
import { useLatest } from '@/hooks/useLatest'
import { hasRole } from '@/lib/roles'
import { cn } from '@/lib/utils'

const REFRESH_MS = 60_000
const RANGES = [7, 14, 30]
const card = 'rounded-lg border border-border bg-card'

export default function DashboardPage() {
  const { t, i18n } = useTranslation()
  const { user } = useAuth()
  const [data, setData] = useState<Dashboard | null>(null)
  const [events, setEvents] = useState<AppEvent[]>([])
  const [days, setDays] = useState(14)
  const [chartDb, setChartDb] = useState('all')
  const [error, setError] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [now, setNow] = useState(() => Date.now())

  const begin = useLatest()
  const load = useCallback(() => {
    const isLatest = begin()
    setRefreshing(true)
    dashboardApi
      .get(days)
      .then((d) => {
        if (!isLatest()) return
        setData(d)
        setError(false)
        setNow(Date.now())
      })
      .catch(() => isLatest() && setError(true))
      .finally(() => isLatest() && setRefreshing(false))
    systemEventsApi.list({ limit: 6 }).then((p) => setEvents(p.events)).catch(() => undefined)
  }, [days, begin])

  useEffect(load, [load])
  useEffect(() => {
    // Keep the board current without reloads, but not while the tab is hidden.
    const id = window.setInterval(() => {
      if (document.visibilityState === 'visible') load()
    }, REFRESH_MS)
    return () => window.clearInterval(id)
  }, [load])

  const dbs = data?.databases ?? []
  const attention = data?.attention ?? []
  const series = useMemo(() => combineDaily(dbs, chartDb === 'all' || dbs.some((d) => d.id === chartDb) ? chartDb : 'all'), [dbs, chartDb])
  const total24 = dbs.reduce((s, d) => s + d.changes_24h, 0)
  const prev24 = dbs.reduce((s, d) => s + d.changes_prev_24h, 0)
  const trend = trendPercent(total24, prev24)
  const schema7 = dbs.reduce((s, d) => s + d.schema_changes_7d, 0)
  const anomalies7 = dbs.reduce((s, d) => s + d.anomalies_7d, 0)
  const states = dbs.map((d) => healthOf(d, attention))
  const needAttention = states.filter((s) => s === 'error' || s === 'warning').length
  const waiting = states.filter((s) => s === 'waiting').length
  const lastExport = data?.dumps?.last_exports.filter((e) => e.status === 'succeeded' && e.at).sort((a, b) => (b.at ?? '').localeCompare(a.at ?? ''))[0]

  return (
    <div>
      <PageHeader
        title={t('dashboard.title')}
        description={t('dashboard.description')}
        actions={
          <div className="flex items-center gap-2">
            <label className="sr-only" htmlFor="dash-range">
              {t('dashboard.range')}
            </label>
            <select id="dash-range" value={days} onChange={(e) => setDays(Number(e.target.value))} className="rounded-md border border-border bg-background px-2 py-1.5 text-sm">
              {RANGES.map((r) => (
                <option key={r} value={r}>
                  {t('dashboard.lastDays', { count: r })}
                </option>
              ))}
            </select>
            <button onClick={load} disabled={refreshing} className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-sm hover:bg-muted disabled:opacity-60" aria-label={t('dashboard.refresh')}>
              <RefreshCw size={14} className={cn(refreshing && 'animate-spin')} aria-hidden="true" />
              <span className="hidden sm:inline">{t('dashboard.refresh')}</span>
            </button>
          </div>
        }
      />

      <div className="space-y-5 px-4 py-4 md:px-8 md:py-6">
        {error && !data && (
          <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">
            {t('dashboard.loadFailed')}
          </p>
        )}
        {error && data && (
          <p role="status" className="rounded-md bg-diff-update-bg px-3 py-2 text-sm text-diff-update">
            {t('dashboard.refreshFailed', { when: new Date(now).toLocaleTimeString() })}
          </p>
        )}
        {!data && !error && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}

        {data && dbs.length === 0 && (
          <div className={cn(card, 'border-dashed p-10 text-center')}>
            <Database className="mx-auto mb-3 text-muted-foreground" size={26} aria-hidden="true" />
            <p className="font-medium text-foreground">{t('dashboard.emptyTitle')}</p>
            <p className="mx-auto mt-1 max-w-md text-sm text-muted-foreground">{hasRole(user, 'admin') ? t('dashboard.emptyBody') : t('databases.emptyBodyViewer')}</p>
            {hasRole(user, 'admin') && <Link to="/databases" className="mt-4 inline-block rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90">
              {t('dashboard.addDatabase')}
            </Link>}
          </div>
        )}

        {data && dbs.length > 0 && (
          <>
            <section aria-label={t('dashboard.kpis')} className="grid grid-cols-2 gap-3 lg:grid-cols-4">
              <Kpi
                icon={Database}
                label={t('dashboard.monitoredDatabases')}
                value={dbs.length}
                hint={needAttention > 0 ? t('dashboard.needAttention', { count: needAttention }) : waiting > 0 ? t('dashboard.someWaiting', { count: waiting }) : t('dashboard.allHealthy')}
                hintTone={needAttention > 0 ? 'bad' : waiting > 0 ? undefined : 'good'}
              />
              <Kpi
                icon={Activity}
                label={t('dashboard.changes24h')}
                value={total24.toLocaleString()}
                hint={trend === null ? t('dashboard.trendNew') : trend === 0 ? t('dashboard.trendFlat') : t('dashboard.trendVs', { pct: `${trend > 0 ? '+' : ''}${trend}%` })}
                trend={trend}
              />
              <Kpi icon={GitCompareArrows} label={t('dashboard.schema7d')} value={schema7} hint={t('dashboard.anomalies7d', { count: anomalies7 })} />
              {data.dumps ? (
                <Kpi
                  icon={FileDown}
                  label={t('dashboard.lastExport')}
                  value={lastExport ? timeAgo(lastExport.at, now, i18n.language) : t('dashboard.never')}
                  hint={t('dashboard.dumpsWeek', { ok: data.dumps.succeeded_7d, failed: data.dumps.failed_7d })}
                  hintTone={data.dumps.failed_7d > 0 ? 'bad' : undefined}
                  small
                />
              ) : (
                <Kpi icon={ShieldCheck} label={t('dashboard.anomalies')} value={anomalies7} hint={t('dashboard.last7d')} />
              )}
            </section>

            <section aria-labelledby="dash-attention" className={card}>
              <h2 id="dash-attention" className="flex items-center gap-2 border-b border-border px-4 py-3 text-sm font-medium">
                {attention.length === 0 ? <CheckCircle2 size={15} className="text-diff-insert" aria-hidden="true" /> : <AlertTriangle size={15} className="text-diff-update" aria-hidden="true" />}
                {t('dashboard.attention')}
                {attention.length > 0 && <span className="rounded-full bg-muted px-2 py-0.5 text-xs">{attention.length}</span>}
              </h2>
              {attention.length === 0 ? (
                <p className="px-4 py-5 text-sm text-muted-foreground">{waiting > 0 ? t('dashboard.allClearWaiting') : t('dashboard.allClear')}</p>
              ) : (
                <ul className="divide-y divide-border">
                  {attention.map((a, i) => (
                    <AttentionRow key={`${a.kind}-${a.database_id ?? ''}-${i}`} a={a} />
                  ))}
                </ul>
              )}
            </section>

            <div className="grid gap-5 lg:grid-cols-3">
              <section aria-labelledby="dash-activity" className={cn(card, 'min-w-0 p-4 lg:col-span-2')}>
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <h2 id="dash-activity" className="text-sm font-medium">
                    {t('dashboard.activityTimeline')}
                  </h2>
                  <select aria-label={t('dashboard.chartDatabase')} value={chartDb} onChange={(e) => setChartDb(e.target.value)} className="rounded-md border border-border bg-background px-2 py-1 text-sm">
                    <option value="all">{t('dashboard.allDatabases')}</option>
                    {dbs.map((d) => (
                      <option key={d.id} value={d.id}>
                        {d.name}
                      </option>
                    ))}
                  </select>
                </div>
                <DiffActivityChart data={series} />
              </section>

              <section aria-labelledby="dash-top" className={cn(card, 'min-w-0 p-4')}>
                <h2 id="dash-top" className="mb-3 text-sm font-medium">
                  {t('dashboard.topTables')}
                </h2>
                {data.top_tables.length === 0 ? (
                  <p className="text-sm text-muted-foreground">{t('dashboard.noChanges7d')}</p>
                ) : (
                  <ol className="space-y-2.5">
                    {data.top_tables.slice(0, 6).map((tb) => {
                      const max = data.top_tables[0].changes
                      return (
                        <li key={`${tb.database_id}.${tb.table}`}>
                          <div className="flex items-baseline justify-between gap-2 text-sm">
                            <span className="min-w-0 truncate font-medium" title={tb.table}>
                              {tb.table}
                            </span>
                            <span className="shrink-0 tabular-nums text-muted-foreground">{tb.changes.toLocaleString()}</span>
                          </div>
                          <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden="true">
                            <div className="h-full rounded-full bg-primary" style={{ width: `${Math.max(4, (tb.changes / max) * 100)}%` }} />
                          </div>
                          {dbs.length > 1 && <p className="mt-0.5 text-xs text-muted-foreground">{tb.database_name}</p>}
                        </li>
                      )
                    })}
                  </ol>
                )}
                <p className="mt-3 text-xs text-muted-foreground">{t('dashboard.last7d')}</p>
              </section>
            </div>

            <section aria-labelledby="dash-health">
              <h2 id="dash-health" className="mb-3 text-sm font-medium">
                {t('dashboard.databaseHealth')}
              </h2>
              <ul className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
                {dbs.map((d, i) => (
                  <li key={d.id} className={cn(card, 'min-w-0 p-4')}>
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <p className="truncate font-medium" title={d.name}>
                          {d.name}
                        </p>
                        <p className="text-xs text-muted-foreground">{engineName(d.engine_type)}</p>
                      </div>
                      <HealthBadge state={states[i]} />
                    </div>
                    <div className="mt-3 flex items-end justify-between gap-3">
                      <div>
                        <p className="text-2xl font-semibold tabular-nums">{d.changes_24h.toLocaleString()}</p>
                        <p className="text-xs text-muted-foreground">{t('dashboard.changes24hShort')}</p>
                      </div>
                      <Sparkline values={d.daily.map(dayTotal)} className="h-8 w-28 text-primary" />
                    </div>
                    <p className="mt-3 text-xs text-muted-foreground">
                      {d.last_scan_at ? t('dashboard.lastScan', { when: timeAgo(d.last_scan_at, now, i18n.language) }) : d.is_active ? t('dashboard.neverScanned') : t('dashboard.pausedNote')}
                      {d.schema_changes_7d > 0 && ` · ${t('dashboard.schemaShort', { count: d.schema_changes_7d })}`}
                      {d.anomalies_7d > 0 && ` · ${t('dashboard.anomaliesShort', { count: d.anomalies_7d })}`}
                    </p>
                  </li>
                ))}
              </ul>
            </section>

            <div className="grid gap-5 lg:grid-cols-2">
              <section aria-labelledby="dash-recent" className={cn(card, 'min-w-0')}>
                <div className="flex items-center justify-between border-b border-border px-4 py-3">
                  <h2 id="dash-recent" className="text-sm font-medium">
                    {t('dashboard.recentChanges')}
                  </h2>
                  <Link to="/diff-timeline" className="text-xs text-primary hover:underline">
                    {t('dashboard.openTimeline')}
                  </Link>
                </div>
                {data.recent.length === 0 ? (
                  <p className="px-4 py-5 text-sm text-muted-foreground">{t('dashboard.noChangesYet')}</p>
                ) : (
                  <ul className="divide-y divide-border">
                    {data.recent.map((c) => (
                      <li key={c.id}>
                      <Link to={`/diff-timeline?db=${encodeURIComponent(c.database_id)}&tableName=${encodeURIComponent(c.table)}`} className="flex items-center gap-3 px-4 py-2 text-sm hover:bg-muted/60">
                        <ChangeBadge type={c.change_type} />
                        <span className="min-w-0 flex-1 truncate">
                          <span className="font-medium">{c.table}</span>
                          <span className="text-muted-foreground"> · {readableRowKey(c.primary_key) || '—'}</span>
                          {dbs.length > 1 && <span className="text-muted-foreground"> · {c.database_name}</span>}
                        </span>
                        <span className="shrink-0 text-xs text-muted-foreground">{timeAgo(c.detected_at, now, i18n.language)}</span>
                      </Link>
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              {data.dumps ? (
                <section aria-labelledby="dash-dumps" className={cn(card, 'min-w-0')}>
                  <div className="flex items-center justify-between border-b border-border px-4 py-3">
                    <h2 id="dash-dumps" className="text-sm font-medium">
                      {t('dashboard.dumps')}
                    </h2>
                    <Link to="/dumps" className="text-xs text-primary hover:underline">
                      {t('dashboard.openDumps')}
                    </Link>
                  </div>
                  <dl className="grid grid-cols-2 gap-3 px-4 py-3 text-sm sm:grid-cols-4">
                    <Stat label={t('dashboard.dumpsRunning')} value={data.dumps.running} />
                    <Stat label={t('dashboard.dumpsFailed')} value={data.dumps.failed_7d} bad={data.dumps.failed_7d > 0} />
                    <Stat label={t('dashboard.dumpsStored')} value={formatBytes(data.dumps.stored_bytes)} />
                    <Stat label={t('dashboard.dumpsDestinations')} value={`${data.dumps.destinations - data.dumps.destinations_failing}/${data.dumps.destinations}`} bad={data.dumps.destinations_failing > 0} />
                  </dl>
                  {data.dumps.last_exports.length === 0 ? (
                    <p className="border-t border-border px-4 py-4 text-sm text-muted-foreground">{t('dashboard.noExports')}</p>
                  ) : (
                    <ul className="divide-y divide-border border-t border-border">
                      {data.dumps.last_exports.slice(0, 5).map((e) => (
                        <li key={e.job_id} className="flex items-center gap-2 px-4 py-2 text-sm">
                          {e.status === 'succeeded' ? <CheckCircle2 size={14} className="shrink-0 text-diff-insert" aria-hidden="true" /> : <XCircle size={14} className="shrink-0 text-diff-delete" aria-hidden="true" />}
                          <span className="min-w-0 flex-1 truncate">
                            <span className="font-medium">{e.database_name}</span>
                            {e.anonymized && <span className="ml-2 rounded bg-diff-insert-bg px-1.5 py-0.5 text-xs text-diff-insert">{t('dumps.anon.badge')}</span>}
                          </span>
                          <span className="shrink-0 text-xs text-muted-foreground">
                            {e.bytes > 0 && `${formatBytes(e.bytes)} · `}
                            {timeAgo(e.at, now, i18n.language)}
                          </span>
                        </li>
                      ))}
                    </ul>
                  )}
                  <div className="flex gap-2 border-t border-border px-4 py-3">
                    <Link to="/dumps" className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs font-medium hover:bg-muted">
                      <FileDown size={13} aria-hidden="true" />
                      {t('dashboard.exportNow')}
                    </Link>
                    <Link to="/dumps" className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs font-medium hover:bg-muted">
                      <HardDriveUpload size={13} aria-hidden="true" />
                      {t('dashboard.manageStorage')}
                    </Link>
                  </div>
                </section>
              ) : (
                <SystemEvents events={events} />
              )}
            </div>

            {data.dumps && <SystemEvents events={events} />}
          </>
        )}
      </div>
    </div>
  )
}

function SystemEvents({ events }: { events: AppEvent[] }) {
  const { t } = useTranslation()
  return (
    <section aria-labelledby="dash-events" className={cn(card, 'min-w-0')}>
      <div className="flex items-center justify-between border-b border-border px-4 py-3">
        <h2 id="dash-events" className="text-sm font-medium">
          {t('dashboard.recentActivity')}
        </h2>
        <Link to="/system-health" className="text-xs text-primary hover:underline">
          {t('dashboard.openHealth')}
        </Link>
      </div>
      {events.length === 0 ? (
        <p className="px-4 py-5 text-sm text-muted-foreground">{t('dashboard.nothingYet')}</p>
      ) : (
        <ul className="divide-y divide-border">
          {events.map((e) => (
            <li key={e.ID} className="flex items-center justify-between gap-3 px-4 py-2 text-sm">
              <span className="flex min-w-0 items-center gap-2">
                <span className={cn('h-2 w-2 shrink-0 rounded-full', e.Severity === 'ERROR' ? 'bg-diff-delete' : e.Severity === 'WARN' ? 'bg-diff-update' : 'bg-muted-foreground')} aria-hidden="true" />
                <span className="sr-only">{e.Severity}</span>
                <span className="truncate" title={e.Message}>
                  {e.Message}
                </span>
              </span>
              <span className="shrink-0 text-xs text-muted-foreground">{new Date(e.CreatedAt).toLocaleTimeString()}</span>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

function Kpi({
  icon: Icon,
  label,
  value,
  hint,
  hintTone,
  trend,
  small,
}: {
  icon: typeof Database
  label: string
  value: string | number
  hint?: string
  hintTone?: 'good' | 'bad'
  trend?: number | null
  small?: boolean
}) {
  return (
    <div className={cn(card, 'p-4')}>
      <div className="mb-2 flex items-center gap-2 text-muted-foreground">
        <Icon size={15} aria-hidden="true" />
        <span className="text-xs">{label}</span>
      </div>
      <p className={cn('font-semibold tabular-nums text-foreground', small ? 'text-xl' : 'text-2xl')}>{value}</p>
      {hint && (
        <p className={cn('mt-1 flex items-center gap-1 text-xs', hintTone === 'good' ? 'text-diff-insert' : hintTone === 'bad' ? 'text-diff-delete' : 'text-muted-foreground')}>
          {trend != null && trend > 0 && <ArrowUpRight size={13} aria-hidden="true" />}
          {trend != null && trend < 0 && <ArrowDownRight size={13} aria-hidden="true" />}
          {hint}
        </p>
      )}
    </div>
  )
}

function Stat({ label, value, bad }: { label: string; value: string | number; bad?: boolean }) {
  return (
    <div>
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className={cn('text-lg font-semibold tabular-nums', bad && 'text-diff-delete')}>{value}</dd>
    </div>
  )
}

function HealthBadge({ state }: { state: HealthState }) {
  const { t } = useTranslation()
  const map: Record<HealthState, { icon: ReactNode; cls: string }> = {
    healthy: { icon: <CheckCircle2 size={12} aria-hidden="true" />, cls: 'bg-diff-insert-bg text-diff-insert' },
    warning: { icon: <AlertTriangle size={12} aria-hidden="true" />, cls: 'bg-diff-update-bg text-diff-update' },
    error: { icon: <XCircle size={12} aria-hidden="true" />, cls: 'bg-diff-delete-bg text-diff-delete' },
    waiting: { icon: <Clock size={12} aria-hidden="true" />, cls: 'bg-muted text-muted-foreground' },
    paused: { icon: <PauseCircle size={12} aria-hidden="true" />, cls: 'bg-muted text-muted-foreground' },
  }
  return (
    <span className={cn('inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium', map[state].cls)}>
      {map[state].icon}
      {t(`dashboard.health.${state}`)}
    </span>
  )
}

function ChangeBadge({ type }: { type: 'INSERT' | 'UPDATE' | 'DELETE' }) {
  const { t } = useTranslation()
  const cls = type === 'INSERT' ? 'bg-diff-insert-bg text-diff-insert' : type === 'DELETE' ? 'bg-diff-delete-bg text-diff-delete' : 'bg-diff-update-bg text-diff-update'
  const key = type === 'INSERT' ? 'insert' : type === 'DELETE' ? 'delete' : 'update'
  return <span className={cn('min-w-16 shrink-0 rounded px-1.5 py-0.5 text-center text-xs font-medium', cls)}>{t(`dashboard.chart.${key}`)}</span>
}

function AttentionRow({ a }: { a: DashAttention }) {
  const { t } = useTranslation()
  const Icon = a.severity === 'error' ? XCircle : a.severity === 'warning' ? AlertTriangle : Info
  const tone = a.severity === 'error' ? 'text-diff-delete' : a.severity === 'warning' ? 'text-diff-update' : 'text-muted-foreground'
  const name = a.database_name ?? ''
  const title = t(`dashboard.att.${a.kind}`, { name, count: a.count, minutes: a.minutes ?? 0, ago: formatAge(a.minutes ?? 0, t) })
  return (
    <li>
      <Link to={a.href} className="flex items-start gap-3 px-4 py-3 text-sm hover:bg-muted/60">
        <Icon size={16} className={cn('mt-0.5 shrink-0', tone)} aria-hidden="true" />
        <span className="min-w-0 flex-1">
          <span className="block font-medium text-foreground">{title}</span>
          {a.detail && <span className="mt-0.5 block break-words text-xs text-muted-foreground">{a.detail}</span>}
        </span>
        <span className="shrink-0 text-xs text-primary">{t('dashboard.review')}</span>
      </Link>
    </li>
  )
}

function formatAge(minutes: number, t: (k: string, o?: Record<string, unknown>) => string): string {
  if (minutes < 120) return t('dashboard.minutesShort', { count: minutes })
  if (minutes < 2880) return t('dashboard.hoursShort', { count: Math.round(minutes / 60) })
  return t('dashboard.daysShort', { count: Math.round(minutes / 1440) })
}
