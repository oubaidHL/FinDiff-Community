// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AlertTriangle, Info, XCircle, Filter, X } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import { useDatabases } from '@/components/layout/DatabaseSelect'
import Pagination, { PAGE_SIZE_OPTIONS } from '@/components/ui/Pagination'
import { systemEventsApi, type AppEvent } from '@/api/systemEvents'
import { cn } from '@/lib/utils'
import { useUrlFilters } from '@/hooks/useUrlFilters'

const SEVERITY_STYLES: Record<AppEvent['Severity'], string> = {
  INFO: 'text-muted-foreground',
  WARN: 'text-diff-update',
  ERROR: 'text-diff-delete',
}

const SEVERITY_ICON = { INFO: Info, WARN: AlertTriangle, ERROR: XCircle }

type Filters = {
  severity: string
  sourceModule: string
  databaseId: string
  from: string
  to: string
}

const EMPTY_FILTERS: Filters = { severity: '', sourceModule: '', databaseId: '', from: '', to: '' }

export default function SystemHealthPage() {
  const { t } = useTranslation()
  const { databases } = useDatabases()
  const [events, setEvents] = useState<AppEvent[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(0)
  const [pageSize, setPageSize] = useState<number>(PAGE_SIZE_OPTIONS[0])
  const [filters, patchFilters] = useUrlFilters(EMPTY_FILTERS)
  const [showFilters, setShowFilters] = useState(() => Object.values(filters).some((v) => v !== ''))
  const [loading, setLoading] = useState(true)
  const [loadFailed, setLoadFailed] = useState(false)

  useEffect(() => {
    let alive = true // ignore a late answer for an earlier filter, period or page
    setLoading(true)
    systemEventsApi
      .list({
        limit: pageSize,
        offset: page * pageSize,
        severity: filters.severity || undefined,
        sourceModule: filters.sourceModule || undefined,
        databaseId: filters.databaseId || undefined,
        from: filters.from ? new Date(filters.from).toISOString() : undefined,
        to: filters.to ? new Date(filters.to).toISOString() : undefined,
      })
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
  }, [page, pageSize, filters])

  function handlePageSizeChange(size: number) {
    setPageSize(size)
    setPage(0)
  }

  function updateFilter(patch: Partial<Filters>) {
    patchFilters(patch)
    setPage(0)
  }

  const filtersActive = Object.values(filters).some((v) => v !== '')

  return (
    <div>
      <PageHeader
        title={t('systemHealth.title')}
        description={t('systemHealth.description')}
        actions={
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
        }
      />

      <div className="px-4 py-4 md:px-8 md:py-6">
        {showFilters && (
          <div className="mb-4 flex flex-wrap items-end gap-3 rounded-md border border-border bg-card p-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.severity')}</label>
              <select aria-label={t('filters.severity')}
                value={filters.severity}
                onChange={(e) => updateFilter({ severity: e.target.value })}
                className="rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
              >
                <option value="">{t('filters.allSeverities')}</option>
                <option value="INFO">INFO</option>
                <option value="WARN">WARN</option>
                <option value="ERROR">ERROR</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.sourceModule')}</label>
              <input aria-label={t('filters.sourceModule')}
                value={filters.sourceModule}
                onChange={(e) => updateFilter({ sourceModule: e.target.value })}
                placeholder={t('filters.sourceModulePlaceholder')}
                className="rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
              />
            </div>
            {databases.length > 0 && (
              <div>
                <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.database')}</label>
                <select aria-label={t('filters.database')}
                  value={filters.databaseId}
                  onChange={(e) => updateFilter({ databaseId: e.target.value })}
                  className="rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
                >
                  <option value="">{t('filters.allDatabases')}</option>
                  {databases.map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.name}
                    </option>
                  ))}
                </select>
              </div>
            )}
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

        {loading && events.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
        ) : loadFailed ? (
          <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{t('common.loadFailed')}</p>
        ) : events.length === 0 ? (
          <p className="text-sm text-muted-foreground">{filtersActive ? t('systemHealth.noMatch') : t('systemHealth.noEventsYet')}</p>
        ) : (
          <>
            <ul className="divide-y divide-border rounded-md border border-border">
              {events.map((e) => {
                const Icon = SEVERITY_ICON[e.Severity]
                return (
                  <li key={e.ID} className="flex items-start gap-3 px-4 py-3">
                    <Icon size={16} className={cn('mt-0.5 shrink-0', SEVERITY_STYLES[e.Severity])} aria-label={e.Severity} />
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                        <span className="break-all text-sm font-medium text-foreground">{e.EventType}</span>
                        <span className="text-xs text-muted-foreground">{e.SourceModule}</span>
                        <span className="text-xs text-muted-foreground sm:ml-auto">{new Date(e.CreatedAt).toLocaleString()}</span>
                      </div>
                      {/* Never cut: this is where a failure explains itself. */}
                      <p className="mt-0.5 break-words text-sm text-muted-foreground">{e.Message}</p>
                    </div>
                  </li>
                )
              })}
            </ul>
            <Pagination page={page} pageSize={pageSize} total={total} onPageChange={setPage} onPageSizeChange={handlePageSizeChange} />
          </>
        )}
      </div>
    </div>
  )
}
