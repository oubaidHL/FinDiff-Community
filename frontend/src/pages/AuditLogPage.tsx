// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CheckCircle2, ShieldAlert, XCircle, Filter, X } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import Pagination, { PAGE_SIZE_OPTIONS } from '@/components/ui/Pagination'
import { auditApi, type AuditEntry } from '@/api/audit'
import { ApiError } from '@/api/client'
import { useUrlFilters } from '@/hooks/useUrlFilters'
import { cn } from '@/lib/utils'

type Filters = {
  actor: string
  method: string
  route: string
  outcome: string
  from: string
  to: string
}

const EMPTY_FILTERS: Filters = { actor: '', method: '', route: '', outcome: '', from: '', to: '' }

const inputClass = 'rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2'

function outcomeOf(status: number): 'ok' | 'denied' | 'failed' {
  if (status < 400) return 'ok'
  return status === 401 || status === 403 ? 'denied' : 'failed'
}

const OUTCOME_STYLE = {
  ok: { icon: CheckCircle2, className: 'text-diff-insert' },
  denied: { icon: ShieldAlert, className: 'text-diff-update' },
  failed: { icon: XCircle, className: 'text-diff-delete' },
}

export default function AuditLogPage() {
  const { t } = useTranslation()
  const [entries, setEntries] = useState<AuditEntry[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(0)
  const [pageSize, setPageSize] = useState<number>(PAGE_SIZE_OPTIONS[0])
  const [filters, patchFilters] = useUrlFilters(EMPTY_FILTERS)
  const [showFilters, setShowFilters] = useState(() => Object.values(filters).some((v) => v !== ''))
  const [loading, setLoading] = useState(true)
  const [expanded, setExpanded] = useState<string | null>(null)
  const [forbidden, setForbidden] = useState(false)
  const [loadFailed, setLoadFailed] = useState(false)

  useEffect(() => {
    let alive = true // ignore a late answer for an earlier filter, period or page
    setLoading(true)
    auditApi
      .list({
        limit: pageSize,
        offset: page * pageSize,
        actor: filters.actor,
        method: filters.method,
        route: filters.route,
        outcome: filters.outcome,
        from: filters.from ? new Date(filters.from).toISOString() : undefined,
        to: filters.to ? new Date(filters.to).toISOString() : undefined,
      })
      .then((r) => {
        if (!alive) return
        setForbidden(false)
        setLoadFailed(false)
        setEntries(r.entries)
        setTotal(r.total)
      })
      .catch((err) => {
        if (!alive) return
        // 403 means "not an admin", not "nothing recorded" — say so.
        const denied = err instanceof ApiError && err.status === 403
        setForbidden(denied)
        setLoadFailed(!denied)
        setEntries([])
        setTotal(0)
      })
      .finally(() => alive && setLoading(false))
    return () => {
      alive = false
    }
  }, [page, pageSize, filters])

  function updateFilter(patch: Partial<Filters>) {
    patchFilters(patch)
    setPage(0)
  }

  const filtersActive = Object.values(filters).some((v) => v !== '')

  return (
    <div>
      <PageHeader
        title={t('auditLog.title')}
        description={t('auditLog.description')}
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
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('auditLog.actor')}</label>
              <input aria-label={t('auditLog.actor')} value={filters.actor} onChange={(e) => updateFilter({ actor: e.target.value })} className={inputClass} />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('auditLog.method')}</label>
              <select aria-label={t('auditLog.method')} value={filters.method} onChange={(e) => updateFilter({ method: e.target.value })} className={inputClass}>
                <option value="">{t('auditLog.allMethods')}</option>
                {['POST', 'PUT', 'DELETE', 'GET'].map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('auditLog.route')}</label>
              <input aria-label={t('auditLog.route')}
                value={filters.route}
                onChange={(e) => updateFilter({ route: e.target.value })}
                placeholder="/api/users"
                className={inputClass}
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('auditLog.outcome')}</label>
              <select aria-label={t('auditLog.outcome')} value={filters.outcome} onChange={(e) => updateFilter({ outcome: e.target.value })} className={inputClass}>
                <option value="">{t('auditLog.allOutcomes')}</option>
                <option value="ok">{t('auditLog.outcome_ok')}</option>
                <option value="denied">{t('auditLog.outcome_denied')}</option>
                <option value="failed">{t('auditLog.outcome_failed')}</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.from')}</label>
              <input aria-label={t('filters.from')} type="datetime-local" value={filters.from} onChange={(e) => updateFilter({ from: e.target.value })} className={inputClass} />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.to')}</label>
              <input aria-label={t('filters.to')} type="datetime-local" value={filters.to} onChange={(e) => updateFilter({ to: e.target.value })} className={inputClass} />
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

        {loading && entries.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
        ) : forbidden ? (
          <p className="text-sm text-diff-delete">{t('auditLog.forbidden')}</p>
        ) : loadFailed ? (
          <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{t('common.loadFailed')}</p>
        ) : entries.length === 0 ? (
          <p className="text-sm text-muted-foreground">{filtersActive ? t('auditLog.noMatch') : t('auditLog.empty')}</p>
        ) : (
          <>
            <ul className="divide-y divide-border rounded-md border border-border">
              {entries.map((e) => {
                const outcome = outcomeOf(e.status)
                const { icon: Icon, className } = OUTCOME_STYLE[outcome]
                const open = expanded === e.id
                return (
                  <li key={e.id} className="px-4 py-3">
                    <button onClick={() => setExpanded(open ? null : e.id)} className="flex w-full items-start gap-3 rounded text-left" aria-expanded={open}>
                      <Icon size={16} className={cn('mt-0.5 shrink-0', className)} aria-label={t(`auditLog.outcome_${outcome}`)} />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-sm font-medium text-foreground">{e.actor_name}</span>
                          <span className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">{e.method}</span>
                          <span className="min-w-0 break-all font-mono text-xs text-muted-foreground">{e.route}</span>
                          <span className="text-xs text-muted-foreground sm:hidden">{new Date(e.created_at).toLocaleString()}</span>
                        </div>
                      </div>
                      <span className="shrink-0 text-xs text-muted-foreground">HTTP {e.status}</span>
                      <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">{new Date(e.created_at).toLocaleString()}</span>
                    </button>
                    {open && (
                      <div className="mt-2 space-y-2 pl-7 text-xs">
                        {e.params && e.params !== '{}' && (
                          <div>
                            <div className="mb-0.5 font-medium text-muted-foreground">{t('auditLog.target')}</div>
                            <pre className="overflow-x-auto rounded bg-muted p-2 font-mono">{e.params}</pre>
                          </div>
                        )}
                        <div>
                          <div className="mb-0.5 font-medium text-muted-foreground">{t('auditLog.requestBody')}</div>
                          <pre className="overflow-x-auto rounded bg-muted p-2 font-mono">{e.body || t('auditLog.noBody')}</pre>
                        </div>
                      </div>
                    )}
                  </li>
                )
              })}
            </ul>
            <Pagination page={page} pageSize={pageSize} total={total} onPageChange={setPage} onPageSizeChange={(s) => { setPageSize(s); setPage(0) }} />
          </>
        )}
      </div>
    </div>
  )
}
