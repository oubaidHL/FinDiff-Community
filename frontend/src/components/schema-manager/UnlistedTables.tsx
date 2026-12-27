// SPDX-License-Identifier: AGPL-3.0-only

import { useTranslation } from 'react-i18next'
import { mappingsApi, type TableMapping } from '@/api/mappings'

// Monitored names the last scan did not find: tables that are gone, or that never
// belonged to this database. The server does not read them; here they can be switched off.
export default function UnlistedTables({ databaseId, scanned, mappings, onDone }: { databaseId: string; scanned: string[]; mappings: TableMapping[]; onDone: () => void }) {
  const { t } = useTranslation()
  const unlisted = scanned.length === 0 ? [] : mappings.filter((m) => m.is_monitored && !scanned.includes(m.raw_table_name))
  if (unlisted.length === 0) return null

  async function stop(m: TableMapping) {
    await mappingsApi.upsertTableMapping(databaseId, m.raw_table_name, { ...m, is_monitored: false })
    onDone()
  }

  return (
    <div role="status" className="mb-3 rounded-md border border-border bg-card p-2.5 text-xs">
      <p className="text-foreground">{t('schemaManager.unlistedTables')}</p>
      <ul className="mt-1.5 space-y-1.5">
        {unlisted.map((m) => (
          <li key={m.id} className="flex items-center justify-between gap-2">
            <span className="min-w-0 break-all font-mono text-muted-foreground">{m.raw_table_name}</span>
            <button onClick={() => stop(m)} className="shrink-0 rounded border border-border px-1.5 py-0.5 font-medium text-primary hover:bg-muted">
              {t('schemaManager.stopMonitoring')}
            </button>
          </li>
        ))}
      </ul>
    </div>
  )
}
