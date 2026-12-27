// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { noticesApi, type UntickedColumn } from '@/api/notices'

// Up to 1.1.1 switching a column off had no effect. Whoever did it is told once that it has one now,
// because changes in those columns stop being reported without another sign.
export default function UntickedColumnsNotice() {
  const { t } = useTranslation()
  const [columns, setColumns] = useState<UntickedColumn[]>([])
  const [error, setError] = useState(false)

  useEffect(() => {
    noticesApi.untickedColumns().then(setColumns).catch(() => undefined)
  }, [])

  async function dismiss() {
    try {
      await noticesApi.dismissUntickedColumns()
      setColumns([])
    } catch {
      setError(true)
    }
  }

  if (columns.length === 0) return null
  const tables = new Map<string, string[]>()
  for (const c of columns) {
    const name = `${c.database} · ${c.table}`
    tables.set(name, [...(tables.get(name) ?? []), c.column])
  }
  return (
    <section aria-label={t('tableScan.untickedTitle')} className="border-b border-primary/30 bg-primary/10 px-4 py-3 text-sm md:px-8">
      <h2 className="font-semibold text-foreground">{t('tableScan.untickedTitle')}</h2>
      <p className="mt-1 text-foreground">{t('tableScan.untickedText')}</p>
      <ul className="mt-2 max-h-40 space-y-0.5 overflow-y-auto">
        {[...tables].map(([table, names]) => (
          <li key={table} className="break-words text-foreground">
            {table}: <span className="font-mono text-xs">{names.join(', ')}</span>
          </li>
        ))}
      </ul>
      <div className="mt-2 flex flex-wrap items-center gap-4">
        <button onClick={dismiss} className="rounded-md border border-border bg-background px-3 py-1 font-medium text-foreground hover:bg-muted">
          {t('tableScan.untickedDismiss')}
        </button>
        <Link to="/schema-manager" className="font-medium text-primary hover:underline">
          {t('tableScan.untickedOpen')}
        </Link>
        {error && <span role="alert" className="text-diff-delete">{t('tableScan.untickedFailed')}</span>}
      </div>
    </section>
  )
}
