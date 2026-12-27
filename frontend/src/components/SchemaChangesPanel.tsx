// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import Pagination, { PAGE_SIZE_OPTIONS } from '@/components/ui/Pagination'
import { SCHEMA_CHANGE_KINDS, schemaChangesApi, type SchemaChange, type SchemaChangeKind } from '@/api/schemaChanges'
import { cn } from '@/lib/utils'

// Colour by severity of intent: additions are green, removals red, in-place
// alterations amber — the same diff palette used across the app.
const KIND_STYLE: Record<SchemaChangeKind, string> = {
  TABLE_ADDED: 'bg-diff-insert-bg text-diff-insert',
  COLUMN_ADDED: 'bg-diff-insert-bg text-diff-insert',
  TABLE_DROPPED: 'bg-diff-delete-bg text-diff-delete',
  COLUMN_DROPPED: 'bg-diff-delete-bg text-diff-delete',
  COLUMN_TYPE_CHANGED: 'bg-diff-update-bg text-diff-update',
  PRIMARY_KEY_CHANGED: 'bg-diff-update-bg text-diff-update',
}

const inputClass = 'rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2'

export default function SchemaChangesPanel({ databaseId }: { databaseId: string }) {
  const { t } = useTranslation()
  const [changes, setChanges] = useState<SchemaChange[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(0)
  const [pageSize, setPageSize] = useState<number>(PAGE_SIZE_OPTIONS[0])
  const [kind, setKind] = useState('')
  const [tableName, setTableName] = useState('')
  const [loading, setLoading] = useState(true)
  const [loadFailed, setLoadFailed] = useState(false)

  useEffect(() => {
    if (!databaseId) return
    let alive = true // ignore a late answer for an earlier filter or page
    setLoading(true)
    schemaChangesApi
      .list(databaseId, { limit: pageSize, offset: page * pageSize, kind, tableName })
      .then((r) => {
        if (!alive) return
        setChanges(r.changes)
        setTotal(r.total)
        setLoadFailed(false)
      })
      .catch(() => alive && setLoadFailed(true))
      .finally(() => alive && setLoading(false))
    return () => {
      alive = false
    }
  }, [databaseId, page, pageSize, kind, tableName])

  return (
    <div>
      <p className="mb-3 text-sm text-muted-foreground">{t('schemaChanges.description')}</p>
      <div className="mb-4 flex flex-wrap items-end gap-3 rounded-md border border-border bg-card p-3">
        <div>
          <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('schemaChanges.kind')}</label>
          <select aria-label={t('schemaChanges.kind')} value={kind} onChange={(e) => { setKind(e.target.value); setPage(0) }} className={inputClass}>
            <option value="">{t('schemaChanges.allKinds')}</option>
            {SCHEMA_CHANGE_KINDS.map((k) => (
              <option key={k} value={k}>
                {t(`schemaChanges.kind_${k}`)}
              </option>
            ))}
          </select>
        </div>
        <div>
          <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('filters.tableName')}</label>
          <input aria-label={t('filters.tableName')} value={tableName} onChange={(e) => { setTableName(e.target.value); setPage(0) }} placeholder={t('filters.tableNamePlaceholder')} className={inputClass} />
        </div>
      </div>

      {loading && changes.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : loadFailed ? (
        <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{t('common.loadFailed')}</p>
      ) : changes.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('schemaChanges.empty')}</p>
      ) : (
        <>
          <ul className="space-y-2">
            {changes.map((c) => (
              <li key={c.id} className="rounded-md border border-border bg-card p-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className={cn('rounded px-1.5 py-0.5 text-[11px] font-semibold', KIND_STYLE[c.kind] ?? 'bg-muted text-muted-foreground')}>
                    {t(`schemaChanges.kind_${c.kind}`, { defaultValue: c.kind })}
                  </span>
                  <span className="text-sm font-medium text-foreground">{c.table_name}</span>
                  {c.column_name && <span className="font-mono text-xs text-muted-foreground">.{c.column_name}</span>}
                  <span className="ml-auto text-xs text-muted-foreground">{new Date(c.detected_at).toLocaleString()}</span>
                </div>
                {(c.old_value || c.new_value) && (
                  <p className="mt-1 font-mono text-xs text-muted-foreground">
                    {c.old_value || '—'} <span aria-hidden="true">→</span> <span className="sr-only">{t('schemaChanges.to')}</span> {c.new_value || '—'}
                  </p>
                )}
              </li>
            ))}
          </ul>
          <Pagination page={page} pageSize={pageSize} total={total} onPageChange={setPage} onPageSizeChange={(s) => { setPageSize(s); setPage(0) }} />
        </>
      )}
    </div>
  )
}
