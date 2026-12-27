// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AlertTriangle, Clock } from 'lucide-react'
import Pagination, { PAGE_SIZE_OPTIONS } from '@/components/ui/Pagination'
import { anomaliesApi, type Anomaly, type AnomalyKind } from '@/api/anomalies'

const KINDS: AnomalyKind[] = ['ANOMALY_VOLUME_SPIKE', 'ANOMALY_UNUSUAL_HOUR']
const ICON = { ANOMALY_VOLUME_SPIKE: AlertTriangle, ANOMALY_UNUSUAL_HOUR: Clock }
const inputClass = 'rounded-md border border-border bg-background px-2 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2'

export default function AnomaliesPanel({ databaseId }: { databaseId: string }) {
  const { t } = useTranslation()
  const [items, setItems] = useState<Anomaly[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(0)
  const [pageSize, setPageSize] = useState<number>(PAGE_SIZE_OPTIONS[0])
  const [kind, setKind] = useState('')
  const [loading, setLoading] = useState(true)
  const [loadFailed, setLoadFailed] = useState(false)

  useEffect(() => {
    if (!databaseId) return
    let alive = true // ignore a late answer for an earlier filter or page
    setLoading(true)
    anomaliesApi
      .list(databaseId, { limit: pageSize, offset: page * pageSize, kind })
      .then((r) => {
        if (!alive) return
        setItems(r.anomalies)
        setTotal(r.total)
        setLoadFailed(false)
      })
      .catch(() => alive && setLoadFailed(true))
      .finally(() => alive && setLoading(false))
    return () => {
      alive = false
    }
  }, [databaseId, page, pageSize, kind])

  return (
    <div>
      <p className="mb-3 text-sm text-muted-foreground">{t('anomalies.description')}</p>
      <div className="mb-4 rounded-md border border-border bg-card p-3">
        <label className="mb-1 block text-xs font-medium text-muted-foreground">{t('anomalies.kind')}</label>
        <select aria-label={t('anomalies.kind')} value={kind} onChange={(e) => { setKind(e.target.value); setPage(0) }} className={inputClass}>
          <option value="">{t('anomalies.allKinds')}</option>
          {KINDS.map((k) => (
            <option key={k} value={k}>
              {t(`anomalies.kind_${k}`)}
            </option>
          ))}
        </select>
      </div>

      {loading && items.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : loadFailed ? (
        <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">{t('common.loadFailed')}</p>
      ) : items.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('anomalies.empty')}</p>
      ) : (
        <>
          <ul className="space-y-2">
            {items.map((a) => {
              const Icon = ICON[a.kind] ?? AlertTriangle
              return (
                <li key={a.id} className="flex items-start gap-3 rounded-md border border-border bg-card p-3">
                  <Icon size={16} className="mt-0.5 shrink-0 text-diff-update" aria-hidden="true" />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-medium text-foreground">{t(`anomalies.kind_${a.kind}`, { defaultValue: a.kind })}</span>
                      <span className="font-mono text-xs text-muted-foreground">{a.table_name}</span>
                      <span className="ml-auto text-xs text-muted-foreground">{new Date(a.detected_at).toLocaleString()}</span>
                    </div>
                    <p className="mt-1 text-sm text-muted-foreground">{a.detail}</p>
                  </div>
                </li>
              )
            })}
          </ul>
          <Pagination page={page} pageSize={pageSize} total={total} onPageChange={setPage} onPageSizeChange={(s) => { setPageSize(s); setPage(0) }} />
        </>
      )}
    </div>
  )
}
