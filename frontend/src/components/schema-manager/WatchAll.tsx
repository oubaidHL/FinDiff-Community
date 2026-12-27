// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { mappingsApi, type TableMapping } from '@/api/mappings'
import ConfirmDialog from '@/components/ui/ConfirmDialog'

// Starts watching every listed table that is not watched yet. Labels and groups already set are kept.
export default function WatchAll({ databaseId, tables, mappings, onDone }: { databaseId: string; tables: string[]; mappings: Map<string, TableMapping>; onDone: () => void }) {
  const { t } = useTranslation()
  const [asking, setAsking] = useState(false)
  const [progress, setProgress] = useState<{ done: number; count: number } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const todo = tables.filter((name) => !mappings.get(name)?.is_monitored)

  async function run() {
    setAsking(false)
    setError(null)
    const names = todo
    let done = 0
    setProgress({ done, count: names.length })
    try {
      // Saving replaces the whole mapping, so start from what the server has now, not from the screen.
      const current = new Map((await mappingsApi.listTableMappings(databaseId)).map((m) => [m.raw_table_name, m]))
      for (const name of names) {
        setProgress({ done, count: names.length })
        const m = current.get(name)
        await mappingsApi.upsertTableMapping(databaseId, name, {
          business_label: m?.business_label ?? '',
          category_position: m?.category_position ?? '',
          description: m?.description ?? '',
          is_monitored: true,
          is_ai_generated: m?.is_ai_generated ?? false,
          group_id: m?.group_id ?? null,
        })
        done++
      }
    } catch (err) {
      setError(t('tableScan.watchAllFailed', { done, count: names.length, error: err instanceof Error ? err.message : '' }))
    } finally {
      setProgress(null)
      onDone()
    }
  }

  return (
    <>
      {(todo.length > 0 || progress) && (
        <button
          onClick={() => setAsking(true)}
          disabled={progress !== null}
          className="mb-3 w-full rounded-md border border-border px-2 py-1 text-xs font-medium text-foreground hover:bg-muted disabled:opacity-50"
        >
          {progress ? t('tableScan.watchAllBusy', progress) : t('tableScan.watchAll', { count: todo.length })}
        </button>
      )}
      {error && <p role="alert" className="mb-3 text-xs text-diff-delete">{error}</p>}
      <ConfirmDialog
        open={asking}
        title={t('tableScan.watchAllTitle')}
        message={t('tableScan.watchAllConfirm', { count: todo.length })}
        confirmLabel={t('tableScan.watchAllAction')}
        onConfirm={run}
        onCancel={() => setAsking(false)}
      />
    </>
  )
}
