// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { PlayCircle, Loader2, Radio, Filter, X, CalendarClock, Trash2, CheckCircle2, FileDown, Download, History } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import DatabaseSelect, { useDatabases } from '@/components/layout/DatabaseSelect'
import Pagination, { PAGE_SIZE_OPTIONS } from '@/components/ui/Pagination'
import Modal from '@/components/ui/Modal'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import EmptyState from '@/components/ui/EmptyState'
import NoDatabase from '@/components/ui/NoDatabase'
import { readableRowKey } from '@/lib/format'
import { ApiError } from '@/api/client'
import { diffEventsApi, type DiffEvent, type DiffEventListOptions, type SnapshotResult } from '@/api/diffEvents'
import { expectedChangesApi, type ExpectedChange } from '@/api/expectedChanges'
import { reportsApi } from '@/api/reports'
import ChangeValues from '@/components/timeline/ChangeValues'
import RowHistoryModal from '@/components/timeline/RowHistoryModal'
import { useTableLabels, type TableLabels } from '@/hooks/useTableLabels'
import { hasRowHistory } from '@/lib/diffValues'
import { cn } from '@/lib/utils'
import { useDiffEventSocket } from '@/hooks/useWebSocket'
import { useRememberedDatabase } from '@/hooks/useRememberedDatabase'
import { useUrlFilters } from '@/hooks/useUrlFilters'
import SchemaChangesPanel from '@/components/SchemaChangesPanel'
import ReviewBar, { type ReviewState } from '@/components/ReviewBar'
import { reviewApi } from '@/api/review'
import AnomaliesPanel from '@/components/AnomaliesPanel'
import { useAuth } from '@/hooks/useAuth'
import { hasRole } from '@/lib/roles'
import { Link, useSearchParams } from 'react-router-dom'

const CHANGE_STYLES: Record<DiffEvent['ChangeType'], string> = {
  INSERT: 'bg-diff-insert-bg text-diff-insert',
  DELETE: 'bg-diff-delete-bg text-diff-delete',
  UPDATE: 'bg-diff-update-bg text-diff-update',
}

type Filters = {
  changeType: string
  tableName: string
  from: string
  to: string
  expected: string // '', 'true', 'false'
  review: string // '', 'open', 'acknowledged', 'mine' (assigned to me)
}

const EMPTY_FILTERS: Filters = { changeType: '', tableName: '', from: '', to: '', expected: '', review: '' }

// Single place that turns the filter form into API options, shared by the
// list query and the CSV export so an export always matches what's on screen.
function currentListOptions(f: Filters, me?: string): DiffEventListOptions {
  return {
    changeType: f.changeType || undefined,
    tableName: f.tableName || undefined,
    from: f.from ? new Date(f.from).toISOString() : undefined,
    to: f.to ? new Date(f.to).toISOString() : undefined,
    expected: f.expected ? f.expected === 'true' : undefined,
    review: f.review === 'open' || f.review === 'acknowledged' ? f.review : undefined,
    assignee: f.review === 'mine' ? me : undefined,
  }
}

export default function DiffTimelinePage() {
  const { t } = useTranslation()
  const { databases, loading: databasesLoading, failed: databasesFailed } = useDatabases()
  const { user } = useAuth()
  const isEditor = hasRole(user, 'editor')
  const [assignable, setAssignable] = useState<string[]>([])
  useEffect(() => {
    reviewApi.assignable().then(setAssignable).catch(() => setAssignable([]))
  }, [])
  function patchEvent(id: string, patch: ReviewState) {
    setEvents((evs) => evs.map((e) => (e.ID === id ? { ...e, ...patch } : e)))
  }
  async function acknowledgePage() {
    const ids = events.filter((e) => (e.ReviewStatus ?? 'open') === 'open').map((e) => e.ID)
    if (ids.length === 0) return
    setActionError(null)
    try {
      await reviewApi.acknowledge(ids)
    } catch (err) {
      setActionError(err instanceof ApiError ? err.message : t('diffTimeline.acknowledgeFailed'))
      return
    }
    setEvents((evs) => evs.map((e) => (ids.includes(e.ID) ? { ...e, ReviewStatus: 'acknowledged', AcknowledgedBy: e.AcknowledgedBy || user?.username } : e)))
  }
  const [searchParams, setSearchParams] = useSearchParams()
  type View = 'data' | 'schema' | 'anomalies'
  const rawView = searchParams.get('view')
  const view: View = rawView === 'schema' || rawView === 'anomalies' ? rawView : 'data'
  function setView(v: View) {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (v === 'data') next.delete('view')
        else next.set('view', v)
        return next
      },
      { replace: true },
    )
  }
  const [databaseId, setDatabaseId] = useRememberedDatabase(databases, searchParams.get('db') ?? undefined)
  const [events, setEvents] = useState<DiffEvent[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(0)
  const [pageSize, setPageSize] = useState<number>(PAGE_SIZE_OPTIONS[0])
  const [filters, patchFilters] = useUrlFilters(EMPTY_FILTERS)
  const [showFilters, setShowFilters] = useState(() => Object.values(filters).some((v) => v !== ''))
  const [loading, setLoading] = useState(true)
  const [loadFailed, setLoadFailed] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [snapshotting, setSnapshotting] = useState(false)
  const [lastResult, setLastResult] = useState<SnapshotResult[] | null>(null)
  const [liveIds, setLiveIds] = useState<Set<string>>(new Set())
  const [connected, setConnected] = useState(false)
  const [showExpectedManager, setShowExpectedManager] = useState(false)
  const [showReportModal, setShowReportModal] = useState(false)
  const [historyOf, setHistoryOf] = useState<DiffEvent | null>(null)
  const labels = useTableLabels(databaseId, events.map((e) => e.TableName))
  const databaseIdRef = useRef(databaseId)
  databaseIdRef.current = databaseId
  const pageRef = useRef(page)
  pageRef.current = page

  useDiffEventSocket(
    setConnected,
    (event) => {
      // Only merge events for the database currently on screen, and only
      // on page 0 with no active filters — a live event belongs at the top
      // of the unfiltered first page; splicing it in elsewhere would shift
      // everything else on that view unpredictably or contradict a filter.
      const noFiltersActive = !filters.changeType && !filters.tableName && !filters.from && !filters.to && !filters.expected && !filters.review
      if (event.DatabaseID !== databaseIdRef.current || pageRef.current !== 0 || !noFiltersActive) return
      setEvents((prev) => (prev.some((e) => e.ID === event.ID) ? prev : [event, ...prev].slice(0, pageSize)))
      setTotal((t) => t + 1)
      setLiveIds((prev) => new Set(prev).add(event.ID))
      setTimeout(() => {
        setLiveIds((prev) => {
          const next = new Set(prev)
          next.delete(event.ID)
          return next
        })
      }, 4000)
    },
  )

  // Raised to load the list again with whatever is chosen at that moment.
  const [reload, setReload] = useState(0)

  useEffect(() => {
    if (!databaseId) return
    let alive = true // a late answer for an earlier database, page or filter must not replace the current list
    setLoading(true)
    diffEventsApi
      .list(databaseId, { limit: pageSize, offset: page * pageSize, ...currentListOptions(filters, user?.username) })
      .then((result) => {
        if (!alive) return
        setEvents(result.events)
        setTotal(result.total)
        setLoadFailed(false)
      })
      .catch(() => alive && setLoadFailed(true))
      .finally(() => alive && setLoading(false))
    return () => {
      alive = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [databaseId, page, pageSize, filters, reload])

  function handleDatabaseChange(id: string) {
    if (id === databaseId) return
    setDatabaseId(id)
    setLastResult(null)
    setActionError(null)
    setEvents([])
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        next.set('db', id)
        return next
      },
      { replace: true },
    )
    setPage(0)
  }

  function handlePageSizeChange(size: number) {
    setPageSize(size)
    setPage(0)
  }

  function updateFilter(patch: Partial<Filters>) {
    patchFilters(patch)
    setPage(0)
  }

  const filtersActive =
    filters.changeType !== '' || filters.tableName !== '' || filters.from !== '' || filters.to !== '' || filters.expected !== '' || filters.review !== ''

  async function handleSnapshot() {
    if (!databaseId) return
    setSnapshotting(true)
    setActionError(null)
    try {
      const result = await diffEventsApi.triggerSnapshot(databaseId)
      if (databaseIdRef.current !== databaseId) return
      setLastResult(result ?? [])
      setPage(0)
      setReload((n) => n + 1)
    } catch (err) {
      if (databaseIdRef.current !== databaseId) return
      setLastResult(null)
      setActionError(t('diffTimeline.snapshotFailed', { error: err instanceof ApiError ? err.message : t('login.genericError') }))
    } finally {
      setSnapshotting(false)
    }
  }

  return (
    <div>
      <PageHeader
        title={t('diffTimeline.title')}
        description={t('diffTimeline.description')}
        actions={
          <div className="flex items-center gap-2">
            <span
              className={cn(
                'flex items-center gap-1.5 rounded-full px-2 py-1 text-xs font-medium',
                connected ? 'bg-diff-insert-bg text-diff-insert' : 'bg-muted text-muted-foreground',
              )}
              title={connected ? t('diffTimeline.liveConnected') : t('diffTimeline.liveDisconnected')}
            >
              <Radio size={12} className={connected ? 'animate-pulse' : ''} />
              {connected ? t('diffTimeline.live') : t('diffTimeline.reconnecting')}
            </span>
            <DatabaseSelect databases={databases} value={databaseId} onChange={handleDatabaseChange} />
            {isEditor && (
            <button
              onClick={() => setShowExpectedManager(true)}
              disabled={!databaseId}
              className="flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-muted-foreground hover:bg-muted disabled:opacity-50"
            >
              <CalendarClock size={14} />
              {t('diffTimeline.manageExpected')}
            </button>
            )}
            <button
              onClick={() => setShowReportModal(true)}
              disabled={!databaseId}
              className="flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-muted-foreground hover:bg-muted disabled:opacity-50"
            >
              <FileDown size={14} />
              {t('diffTimeline.exportReport')}
            </button>
            <a
              href={databaseId ? diffEventsApi.exportCsvUrl(databaseId, currentListOptions(filters, user?.username)) : undefined}
              aria-disabled={!databaseId}
              title={filtersActive ? t('diffTimeline.exportCsvFiltered') : t('diffTimeline.exportCsvAll')}
              className={cn(
                'flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-muted-foreground hover:bg-muted',
                !databaseId && 'pointer-events-none opacity-50',
              )}
            >
              <Download size={14} />
              {t('diffTimeline.exportCsv')}
            </a>
            <button
              onClick={() => setShowFilters((v) => !v)}
              aria-expanded={showFilters}
              className={cn(
                'flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-sm font-medium',
                filtersActive ? 'border-primary text-primary' : 'border-border text-muted-foreground hover:bg-muted',
              )}
            >
              <Filter size={14} />
              {t('filters.title')}
            </button>
            {isEditor && (
            <button
              onClick={handleSnapshot}
              disabled={!databaseId || snapshotting}
              className="flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              {snapshotting ? <Loader2 size={14} className="animate-spin" /> : <PlayCircle size={14} />}
              {t('diffTimeline.snapshotNow')}
            </button>
            )}
          </div>
        }
      />

      <div className="px-4 py-4 md:px-8 md:py-6">
        {!databasesLoading && databases.length === 0 ? (
          databasesFailed ? <p role="alert" className="text-sm text-diff-delete">{t('common.loadFailed')}</p> : <NoDatabase />
        ) : (
        <>
        <div role="tablist" className="mb-4 flex gap-1 border-b border-border">
          {(['data', 'schema', 'anomalies'] as const).map((v) => (
            <button
              key={v}
              role="tab"
              aria-selected={view === v}
              onClick={() => setView(v)}
              className={cn(
                '-mb-px border-b-2 px-3 py-1.5 text-sm font-medium',
                view === v ? 'border-primary text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground',
              )}
            >
              {t(`diffTimeline.view_${v}`)}
            </button>
          ))}
        </div>

        {view === 'schema' ? (
          databaseId && <SchemaChangesPanel key={databaseId} databaseId={databaseId} />
        ) : view === 'anomalies' ? (
          databaseId && <AnomaliesPanel key={databaseId} databaseId={databaseId} />
        ) : (
          <>
        {showFilters && (
          <div className="mb-4 flex flex-wrap items-end gap-3 rounded-md border border-border bg-card p-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.changeType')}</label>
              <select aria-label={t('filters.changeType')}
                value={filters.changeType}
                onChange={(e) => updateFilter({ changeType: e.target.value })}
                className="rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
              >
                <option value="">{t('filters.allChangeTypes')}</option>
                <option value="INSERT">INSERT</option>
                <option value="UPDATE">UPDATE</option>
                <option value="DELETE">DELETE</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.tableName')}</label>
              <input aria-label={t('filters.tableName')}
                value={filters.tableName}
                onChange={(e) => updateFilter({ tableName: e.target.value })}
                placeholder={t('filters.tableNamePlaceholder')}
                className="rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.from')}</label>
              <input aria-label={t('filters.from')}
                type="datetime-local"
                value={filters.from}
                onChange={(e) => updateFilter({ from: e.target.value })}
                className="rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.to')}</label>
              <input aria-label={t('filters.to')}
                type="datetime-local"
                value={filters.to}
                onChange={(e) => updateFilter({ to: e.target.value })}
                className="rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.expected')}</label>
              <select aria-label={t('filters.expected')}
                value={filters.expected}
                onChange={(e) => updateFilter({ expected: e.target.value })}
                className="rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
              >
                <option value="">{t('filters.allExpected')}</option>
                <option value="true">{t('filters.expectedYes')}</option>
                <option value="false">{t('filters.expectedNo')}</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.review')}</label>
              <select aria-label={t('filters.review')}
                value={filters.review}
                onChange={(e) => updateFilter({ review: e.target.value })}
                className="rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
              >
                <option value="">{t('filters.reviewAll')}</option>
                <option value="open">{t('filters.reviewOpen')}</option>
                <option value="acknowledged">{t('filters.reviewAcknowledged')}</option>
                <option value="mine">{t('filters.reviewMine')}</option>
              </select>
            </div>
            {filtersActive && (
              <button
                onClick={() => updateFilter(EMPTY_FILTERS)}
                className="flex items-center gap-1 rounded-md px-2 py-1.5 text-xs text-muted-foreground hover:text-foreground"
              >
                <X size={12} />
                {t('filters.clear')}
              </button>
            )}
          </div>
        )}

        {actionError && <p role="alert" className="mb-4 break-words rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{actionError}</p>}

        {lastResult && (
          <div role="status" className="mb-4 rounded-md border border-border bg-card p-3 text-sm">
            {lastResult.length === 0 && (
              <p className="text-muted-foreground">
                {t('diffTimeline.nothingWatched')}{' '}
                <Link to="/schema-manager" className="font-medium text-primary hover:underline">
                  {t('databases.chooseTables')}
                </Link>
              </p>
            )}
            {lastResult.map((r) => (
              <p key={r.table_name} className={r.error ? 'break-words text-diff-delete' : 'text-muted-foreground'}>
                <span className="font-medium text-foreground">{r.table_name}</span>:{' '}
                {r.error
                  ? t('diffTimeline.resultFailed', { error: r.error })
                  : r.first_ever
                    ? t('diffTimeline.resultFirstSnapshot', { count: r.row_count })
                    : r.unchanged
                      ? t('diffTimeline.resultNoChanges')
                      : t('diffTimeline.resultChangesDetected', { count: r.diff_count })}
              </p>
            ))}
          </div>
        )}

        {loading && events.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
        ) : loadFailed ? (
          <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{t('common.loadFailed')}</p>
        ) : events.length === 0 && filtersActive ? (
          <EmptyState icon={Filter} title={t('diffTimeline.emptyFiltered')}>
            <button onClick={() => updateFilter(EMPTY_FILTERS)} className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted">
              {t('filters.clear')}
            </button>
          </EmptyState>
        ) : events.length === 0 ? (
          <EmptyState icon={History} title={t('diffTimeline.emptyTitle')} body={t('diffTimeline.emptyBody')}>
            {isEditor && (
              <Link to="/schema-manager" className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted">
                {t('databases.chooseTables')}
              </Link>
            )}
          </EmptyState>
        ) : (
          <>
            {isEditor && events.some((e) => (e.ReviewStatus ?? 'open') === 'open') && (
              <div className="mb-2 flex justify-end">
                <button onClick={acknowledgePage} className="flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1 text-xs font-medium text-foreground hover:bg-muted">
                  <CheckCircle2 size={12} /> {t('review.acknowledgePage', { count: events.filter((e) => (e.ReviewStatus ?? 'open') === 'open').length })}
                </button>
              </div>
            )}
            {/* While a filter or page change loads, the old list stays (dimmed) instead of the page collapsing and jumping. */}
            <ul className={cn('space-y-2 transition-opacity', loading && 'opacity-60')} aria-busy={loading}>
              {events.map((e) => (
                <DiffEventCard
                  key={e.ID}
                  event={e}
                  labels={labels[e.TableName]}
                  onShowHistory={() => setHistoryOf(e)}
                  isLive={liveIds.has(e.ID)}
                  canReview={isEditor}
                  assignable={assignable}
                  me={user?.username ?? ''}
                  onReviewChange={(patch) => patchEvent(e.ID, patch)}
                />
              ))}
            </ul>
            <Pagination page={page} pageSize={pageSize} total={total} onPageChange={setPage} onPageSizeChange={handlePageSizeChange} />
          </>
        )}
          </>
        )}
        </>
        )}
      </div>

      {historyOf && <RowHistoryModal event={historyOf} labels={labels[historyOf.TableName]} onClose={() => setHistoryOf(null)} />}

      {showExpectedManager && databaseId && (
        <ExpectedChangesModal
          databaseId={databaseId}
          databaseName={databases.find((d) => d.id === databaseId)?.name ?? ''}
          onClose={() => setShowExpectedManager(false)}
        />
      )}

      {showReportModal && databaseId && <ComplianceReportModal databaseId={databaseId} onClose={() => setShowReportModal(false)} />}
    </div>
  )
}

function DiffEventCard({ event, labels, onShowHistory, isLive, canReview, assignable, me, onReviewChange }: { event: DiffEvent; labels?: TableLabels; onShowHistory: () => void; isLive: boolean; canReview: boolean; assignable: string[]; me: string; onReviewChange: (patch: ReviewState) => void }) {
  const { t } = useTranslation()
  const rowKey = readableRowKey(event.RowPrimaryKey)

  return (
    <li
      className={cn(
        'rounded-md border border-border bg-card p-3 transition-colors duration-1000',
        isLive && 'border-primary/50 bg-primary/5',
      )}
    >
      <div className="mb-1.5 flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className={cn('rounded px-1.5 py-0.5 text-xs font-medium', CHANGE_STYLES[event.ChangeType])}>{event.ChangeType}</span>
        <span className="min-w-0 break-all text-sm font-medium text-foreground">{labels?.table || event.TableName}</span>
        {labels?.table && <span className="min-w-0 break-all font-mono text-xs text-muted-foreground">{event.TableName}</span>}
        {rowKey && <span className="min-w-0 break-all text-xs font-medium text-foreground">{t('diffTimeline.row', { key: rowKey })}</span>}
        {event.CategoryPosition && <span className="text-xs text-muted-foreground">· {event.CategoryPosition}</span>}
        {isLive && <span className="rounded-full bg-primary/10 px-1.5 py-0.5 text-[10px] font-semibold uppercase text-primary">{t('diffTimeline.newBadge')}</span>}
        {event.Expected && (
          <span className="flex items-center gap-1 rounded-full bg-diff-insert-bg px-1.5 py-0.5 text-[10px] font-semibold uppercase text-diff-insert">
            <CheckCircle2 size={10} />
            {t('diffTimeline.expectedBadge')}
          </span>
        )}
        {hasRowHistory(event) && (
          <button onClick={onShowHistory} className="ml-auto flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
            <History size={12} /> {t('rowHistory.rowHistory')}
          </button>
        )}
        <span className={cn('text-xs text-muted-foreground', !hasRowHistory(event) && 'ml-auto')}>{new Date(event.DetectedAt).toLocaleString()}</span>
      </div>

      <ChangeValues event={event} columnLabels={labels?.columns} />

      <ReviewBar eventId={event.ID} review={event} canEdit={canReview} assignable={assignable} me={me} onChange={onReviewChange} />
    </li>
  )
}

const STATUS_STYLES: Record<ExpectedChange['status'], string> = {
  open: 'bg-muted text-muted-foreground',
  matched: 'bg-diff-insert-bg text-diff-insert',
  expired: 'bg-diff-delete-bg text-diff-delete',
}

function ExpectedChangesModal({ databaseId, databaseName, onClose }: { databaseId: string; databaseName: string; onClose: () => void }) {
  const { t } = useTranslation()
  const [changes, setChanges] = useState<ExpectedChange[]>([])
  const [loading, setLoading] = useState(true)
  const [description, setDescription] = useState('')
  const [tableName, setTableName] = useState('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [pendingDelete, setPendingDelete] = useState<ExpectedChange | null>(null)

  function refresh() {
    setLoading(true)
    expectedChangesApi
      .list(databaseId)
      .then(setChanges)
      .catch(() => setError(t('common.loadFailed')))
      .finally(() => setLoading(false))
  }

  useEffect(refresh, [databaseId])

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    setError(null)
    if (!description || !from || !to) return
    if (new Date(to) <= new Date(from)) {
      setError(t('expectedChanges.wrongOrder'))
      return
    }
    setSubmitting(true)
    try {
      await expectedChangesApi.create({
        database_id: databaseId,
        table_name: tableName || undefined,
        description,
        expected_from: new Date(from).toISOString(),
        expected_to: new Date(to).toISOString(),
      })
      setDescription('')
      setTableName('')
      setFrom('')
      setTo('')
      refresh()
    } catch {
      setError(t('expectedChanges.addFailed'))
    } finally {
      setSubmitting(false)
    }
  }

  async function handleDelete(id: string) {
    setPendingDelete(null)
    try {
      await expectedChangesApi.remove(id)
      setChanges((cs) => cs.filter((c) => c.id !== id))
    } catch {
      setError(t('expectedChanges.deleteFailed'))
    }
  }

  return (
    <Modal open onClose={onClose} title={t('expectedChanges.title', { name: databaseName })} width="max-w-2xl">
      <p className="mb-3 text-sm text-muted-foreground">{t('expectedChanges.intro')}</p>

      <form onSubmit={handleSubmit} className="mb-4 grid grid-cols-1 sm:grid-cols-2 gap-3 rounded-md border border-border bg-muted/40 p-3">
        <div className="sm:col-span-2">
          <label htmlFor="expected-description" className="mb-1 block text-xs font-medium text-muted-foreground">{t('expectedChanges.description')}</label>
          <input
            id="expected-description"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder={t('expectedChanges.descriptionPlaceholder')}
            required
            className="w-full rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
          />
        </div>
        <div>
          <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('expectedChanges.tableNameOptional')}</label>
          <input aria-label={t('expectedChanges.tableNameOptional')}
            value={tableName}
            onChange={(e) => setTableName(e.target.value)}
            placeholder={t('expectedChanges.tableNameAnyPlaceholder')}
            className="w-full rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
          />
        </div>
        <div />
        <div>
          <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('expectedChanges.from')}</label>
          <input aria-label={t('expectedChanges.from')}
            type="datetime-local"
            value={from}
            onChange={(e) => setFrom(e.target.value)}
            required
            className="w-full rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
          />
        </div>
        <div>
          <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('expectedChanges.to')}</label>
          <input aria-label={t('expectedChanges.to')}
            type="datetime-local"
            value={to}
            onChange={(e) => setTo(e.target.value)}
            required
            className="w-full rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
          />
        </div>
        <div className="sm:col-span-2">
          <button
            type="submit"
            disabled={submitting}
            className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {t('expectedChanges.addButton')}
          </button>
        </div>
        {error && <p role="alert" className="sm:col-span-2 rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{error}</p>}
      </form>

      {loading ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : changes.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('expectedChanges.noneYet')}</p>
      ) : (
        <ul className="space-y-2">
          {changes.map((c) => (
            <li key={c.id} className="flex items-center justify-between gap-3 rounded-md border border-border p-2.5 text-sm">
              <div className="min-w-0">
                <p className="truncate font-medium text-foreground">{c.description}</p>
                <p className="text-xs text-muted-foreground">
                  {c.table_name || t('expectedChanges.anyTable')} · {new Date(c.expected_from).toLocaleString()} → {new Date(c.expected_to).toLocaleString()}
                </p>
              </div>
              <div className="flex shrink-0 items-center gap-2">
                <span className={cn('rounded-full px-2 py-0.5 text-[11px] font-medium', STATUS_STYLES[c.status])}>
                  {t(`expectedChanges.status${c.status[0].toUpperCase()}${c.status.slice(1)}`)}
                </span>
                <button onClick={() => setPendingDelete(c)} aria-label={t('expectedChanges.deleteLabel', { name: c.description })} title={t('common.delete')} className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-diff-delete">
                  <Trash2 size={14} />
                </button>
              </div>
            </li>
          ))}
        </ul>
      )}
      <ConfirmDialog
        open={pendingDelete !== null}
        danger
        title={t('expectedChanges.deleteTitle')}
        message={t('expectedChanges.deleteConfirm', { name: pendingDelete?.description ?? '' })}
        confirmLabel={t('common.delete')}
        onConfirm={() => pendingDelete && handleDelete(pendingDelete.id)}
        onCancel={() => setPendingDelete(null)}
      />
    </Modal>
  )
}

function ComplianceReportModal({ databaseId, onClose }: { databaseId: string; onClose: () => void }) {
  const { t } = useTranslation()
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')

  const wrongOrder = Boolean(from && to) && new Date(to) <= new Date(from)
  const canDownload = Boolean(from && to) && !wrongOrder
  const href = canDownload ? reportsApi.complianceReportUrl(databaseId, new Date(from).toISOString(), new Date(to).toISOString()) : undefined

  return (
    <Modal open onClose={onClose} title={t('diffTimeline.exportReport')}>
      <p className="mb-3 text-sm text-muted-foreground">{t('diffTimeline.exportReportIntro')}</p>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <div>
          <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.from')}</label>
          <input aria-label={t('filters.from')}
            type="datetime-local"
            value={from}
            onChange={(e) => setFrom(e.target.value)}
            className="w-full rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
          />
        </div>
        <div>
          <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.to')}</label>
          <input aria-label={t('filters.to')}
            type="datetime-local"
            value={to}
            onChange={(e) => setTo(e.target.value)}
            className="w-full rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
          />
        </div>
      </div>
      {wrongOrder && <p role="alert" className="mt-3 rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{t('expectedChanges.wrongOrder')}</p>}
      <a
        href={href}
        aria-disabled={!canDownload}
        onClick={(e) => {
          if (!canDownload) e.preventDefault()
        }}
        className={cn(
          'mt-4 flex items-center justify-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium',
          canDownload ? 'bg-primary text-primary-foreground hover:opacity-90' : 'cursor-not-allowed bg-muted text-muted-foreground',
        )}
      >
        <FileDown size={14} />
        {t('diffTimeline.downloadPdf')}
      </a>
    </Modal>
  )
}
