// SPDX-License-Identifier: AGPL-3.0-only

import { Fragment, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { statisticsApi, type PartCount, type StatsObject, type StatsTable } from '@/api/statistics'
import Pagination, { PAGE_SIZE_OPTIONS } from '@/components/ui/Pagination'
import { useLatest } from '@/hooks/useLatest'
import { filterTables, TABLE_FILTERS, type TableFilter } from '@/lib/statistics'
import { cn } from '@/lib/utils'

const bad = 'bg-diff-delete-bg text-diff-delete'
const warn = 'bg-diff-update-bg text-diff-update'
const plain = 'bg-muted text-muted-foreground'

function Badges({ o, watched }: { o: StatsObject; watched?: boolean }) {
  const { t } = useTranslation()
  const list: [string, string, string?][] = []
  if (o.missing) list.push(['missing', bad])
  if (o.stale) list.push(['stale', warn])
  if (o.locked) list.push(['locked', warn, o.locked])
  if (o.auto_off) list.push(['autoOff', warn])
  if (list.length === 0 && o.last_analyzed) list.push(['ok', 'bg-diff-insert-bg text-diff-insert'])
  if (o.incremental) list.push(['incremental', plain])
  if (watched) list.push(['watched', plain])
  return (
    <span className="flex flex-wrap gap-1">
      {list.map(([key, cls, title]) => (
        <span key={key} title={title} className={cn('whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium', cls)}>{t(`statistics.badge.${key}`)}</span>
      ))}
    </span>
  )
}

function Cells({ o }: { o: StatsObject }) {
  const { t } = useTranslation()
  const number = (n: number | null) => (n === null ? '—' : n.toLocaleString())
  return (
    <>
      <td className="whitespace-nowrap py-2 pr-4 text-xs text-muted-foreground">
        {o.last_analyzed ? new Date(o.last_analyzed).toLocaleString() : o.missing ? t('statistics.never') : t('statistics.unknown')}
      </td>
      <td className="py-2 pr-4 text-right text-muted-foreground">{number(o.num_rows)}</td>
      <td className="py-2 pr-4 text-right text-muted-foreground">{number(o.changes)}</td>
    </>
  )
}

export default function Tables({ databaseId, tables }: { databaseId: string; tables: StatsTable[] }) {
  const { t } = useTranslation()
  const [filter, setFilter] = useState<TableFilter>('all')
  const [search, setSearch] = useState('')
  const [page, setPage] = useState(0)
  const [pageSize, setPageSize] = useState<number>(PAGE_SIZE_OPTIONS[0])
  const [open, setOpen] = useState('')
  const [parts, setParts] = useState<StatsObject[] | 'failed' | null>(null)
  const begin = useLatest()

  const shown = useMemo(() => filterTables(tables, filter, search), [tables, filter, search])
  const current = Math.min(page, Math.max(0, Math.ceil(shown.length / pageSize) - 1))
  useEffect(() => setOpen(''), [tables]) // a new reading: the open parts are from the old one

  function toggle(table: string) {
    const isLatest = begin()
    setParts(null)
    if (open === table) return setOpen('')
    setOpen(table)
    statisticsApi
      .parts(databaseId, table)
      .then((p) => isLatest() && setParts(p))
      .catch(() => isLatest() && setParts('failed'))
  }

  const count = (key: 'parts' | 'indexes', c: PartCount) => {
    if (c.total === 0) return null
    const wrong = [c.stale > 0 && t('statistics.partsStale', { count: c.stale }), c.missing > 0 && t('statistics.partsMissing', { count: c.missing }), c.locked > 0 && t('statistics.partsLocked', { count: c.locked })].filter(Boolean)
    return (
      <span className="mr-3">
        {t(`statistics.${key}`, { count: c.total })}
        {wrong.length > 0 && <span className="text-diff-update">: {wrong.join(', ')}</span>}
      </span>
    )
  }

  const control = 'rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2'
  return (
    <section className="rounded-lg border border-border bg-card" aria-labelledby="stats-tables">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-3">
        <h2 id="stats-tables" className="text-sm font-semibold text-foreground">{t('statistics.tables')}</h2>
        <div className="flex min-w-0 flex-wrap gap-2">
          <input type="search" aria-label={t('statistics.search')} placeholder={t('statistics.search')} value={search} onChange={(e) => { setSearch(e.target.value); setPage(0) }} className={cn(control, 'min-w-0')} />
          <select aria-label={t('statistics.show')} value={filter} onChange={(e) => { setFilter(e.target.value as TableFilter); setPage(0) }} className={control}>
            {TABLE_FILTERS.map((f) => <option key={f} value={f}>{t(`statistics.filter.${f}`)}</option>)}
          </select>
        </div>
      </div>
      <div className="px-4 py-4">
        {shown.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t('statistics.noTables')}</p>
        ) : (
          <>
            <div className="overflow-x-auto" tabIndex={0} role="group" aria-label={t('statistics.tables')}>
              <table className="w-full text-sm">
                <thead>
                  <tr className="text-left text-xs text-muted-foreground">
                    <th scope="col" className="pb-2 font-medium">{t('statistics.col.table')}</th>
                    <th scope="col" className="pb-2 font-medium">{t('statistics.col.last')}</th>
                    <th scope="col" className="pb-2 pr-4 text-right font-medium">{t('statistics.col.rows')}</th>
                    <th scope="col" className="pb-2 pr-4 text-right font-medium">{t('statistics.col.changes')}</th>
                    <th scope="col" className="pb-2 font-medium">{t('statistics.col.state')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {shown.slice(current * pageSize, (current + 1) * pageSize).map((o) => {
                    const more = o.parts.total + o.indexes.total > 0
                    const isOpen = open === o.table
                    return (
                      <Fragment key={o.table}>
                        <tr>
                          <td className="py-2 pr-4">
                            <span className="flex items-start gap-1">
                              {more ? (
                                <button onClick={() => toggle(o.table)} aria-expanded={isOpen} aria-label={t('statistics.showParts', { table: o.table })} className="mt-0.5 rounded text-muted-foreground hover:bg-muted hover:text-foreground">
                                  {isOpen ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
                                </button>
                              ) : (
                                <span className="w-[15px]" />
                              )}
                              <span>
                                <span className="font-medium text-foreground">{o.table}</span>
                                {more && <span className="block text-xs text-muted-foreground">{count('parts', o.parts)}{count('indexes', o.indexes)}</span>}
                              </span>
                            </span>
                          </td>
                          <Cells o={o} />
                          <td className="py-2"><Badges o={o} watched={o.watched} /></td>
                        </tr>
                        {isOpen && (parts === null || parts === 'failed') && (
                          <tr>
                            <td colSpan={5} className="py-2 pl-6 text-xs text-muted-foreground" role={parts ? 'alert' : 'status'}>{parts ? t('common.loadFailed') : t('common.loading')}</td>
                          </tr>
                        )}
                        {isOpen && Array.isArray(parts) && parts.map((p) => (
                          <tr key={`${p.kind} ${p.name}`} className="bg-muted/40">
                            <td className="py-1.5 pl-6 pr-4 text-xs"><span className="text-muted-foreground">{t(`statistics.kindOf.${p.kind}`)}</span> <span className="font-mono text-foreground">{p.name}</span></td>
                            <Cells o={p} />
                            <td className="py-1.5"><Badges o={p} /></td>
                          </tr>
                        ))}
                      </Fragment>
                    )
                  })}
                </tbody>
              </table>
            </div>
            {shown.length > PAGE_SIZE_OPTIONS[0] && <Pagination page={current} pageSize={pageSize} total={shown.length} onPageChange={setPage} onPageSizeChange={(s) => { setPageSize(s); setPage(0) }} />}
          </>
        )}
      </div>
    </section>
  )
}
