// SPDX-License-Identifier: AGPL-3.0-only

import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TableMetadata } from '@/api/databases'
import { mappingsApi, type TableMapping } from '@/api/mappings'
import { canBeWatermark, strategiesFor } from '@/lib/scanAdvice'

const selectClass = 'w-full rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2'

// Own interval choices, in seconds. A value saved through the API that is not
// in the list is added to it, so that saving never changes it silently.
const INTERVALS = [60, 300, 900, 3600, 6 * 3600, 24 * 3600, 7 * 24 * 3600]

export default function ScanSettings({ engine, table, mapping, onSaved }: { engine: string; table: TableMetadata; mapping: TableMapping; onSaved: () => void }) {
  const { t } = useTranslation()
  const id = useId()
  const [strategy, setStrategy] = useState(strategiesFor(engine).includes(mapping.scan_strategy) ? mapping.scan_strategy : 'full')
  const [column, setColumn] = useState(mapping.watermark_column ?? '')
  const [interval, setInterval] = useState(mapping.snapshot_interval_seconds ?? 0)
  const [saving, setSaving] = useState(false)
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null)

  const intervals = interval && !INTERVALS.includes(interval) ? [...INTERVALS, interval].sort((a, b) => a - b) : INTERVALS

  function intervalLabel(seconds: number) {
    if (seconds % 86400 === 0) return t('tableScan.scanEveryDays', { count: seconds / 86400 })
    if (seconds % 3600 === 0) return t('tableScan.scanEveryHours', { count: seconds / 3600 })
    return t('tableScan.scanEveryMinutes', { count: Math.round(seconds / 60) })
  }

  async function save() {
    setSaving(true)
    setMessage(null)
    try {
      await mappingsApi.updateScanSettings(mapping.id, {
        scan_strategy: strategy,
        watermark_column: strategy === 'watermark' ? column : '',
        full_reconcile_every_n_runs: mapping.full_reconcile_every_n_runs,
        snapshot_interval_seconds: interval || null,
        large_table_ack: mapping.large_table_ack,
      })
      setMessage({ ok: true, text: t('tableScan.scanSaved') })
      onSaved()
    } catch (err) {
      setMessage({ ok: false, text: err instanceof Error ? err.message : t('tableScan.scanSaveFailed') })
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="mt-6 border-t border-border pt-4">
      <h3 className="mb-2 text-sm font-medium text-foreground">{t('tableScan.scanSettings')}</h3>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <div>
          <label htmlFor={`${id}-strategy`} className="mb-1.5 block text-xs font-medium text-muted-foreground">
            {t('tableScan.scanStrategy')}
          </label>
          <select id={`${id}-strategy`} value={strategy} onChange={(e) => setStrategy(e.target.value)} className={selectClass}>
            {strategiesFor(engine).map((s) => (
              <option key={s} value={s}>
                {t(`tableScan.strategy_${s}`)}
              </option>
            ))}
          </select>
        </div>
        <div>
          <label htmlFor={`${id}-interval`} className="mb-1.5 block text-xs font-medium text-muted-foreground">
            {t('tableScan.scanInterval')}
          </label>
          <select id={`${id}-interval`} value={interval} onChange={(e) => setInterval(Number(e.target.value))} className={selectClass}>
            <option value={0}>{t('tableScan.scanIntervalDefault')}</option>
            {intervals.map((s) => (
              <option key={s} value={s}>
                {intervalLabel(s)}
              </option>
            ))}
          </select>
        </div>
        {strategy === 'watermark' && (
          <div>
            <label htmlFor={`${id}-column`} className="mb-1.5 block text-xs font-medium text-muted-foreground">
              {t('tableScan.watermarkColumn')}
            </label>
            <select id={`${id}-column`} value={column} onChange={(e) => setColumn(e.target.value)} className={selectClass}>
              <option value="">{t('tableScan.watermarkChoose')}</option>
              {table.Columns.filter((c) => canBeWatermark(c.DataType) || c.ColumnName === mapping.watermark_column).map((c) => (
                <option key={c.ColumnName} value={c.ColumnName}>
                  {c.ColumnName} ({c.DataType})
                </option>
              ))}
            </select>
          </div>
        )}
      </div>
      <p className="mt-2 text-xs text-muted-foreground">{t(`tableScan.strategyHint_${strategy}`)}</p>
      <button
        onClick={save}
        disabled={saving || (strategy === 'watermark' && !column)}
        className="mt-3 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted disabled:opacity-50"
      >
        {saving ? t('common.saving') : t('tableScan.scanSave')}
      </button>
      {message && (
        <p role={message.ok ? 'status' : 'alert'} className={message.ok ? 'mt-2 text-xs text-muted-foreground' : 'mt-2 text-xs text-diff-delete'}>
          {message.text}
        </p>
      )}
    </section>
  )
}
