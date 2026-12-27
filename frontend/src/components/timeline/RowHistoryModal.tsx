// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { diffEventsApi, type DiffEvent } from '@/api/diffEvents'
import Modal from '@/components/ui/Modal'
import type { TableLabels } from '@/hooks/useTableLabels'
import { readableRowKey } from '@/lib/format'
import ChangeValues from './ChangeValues'

const LIMIT = 100

// Every recorded change of one row, newest first.
export default function RowHistoryModal({ event, labels, onClose }: { event: DiffEvent; labels?: TableLabels; onClose: () => void }) {
  const { t } = useTranslation()
  const [events, setEvents] = useState<DiffEvent[] | null>(null)
  const [total, setTotal] = useState(0)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    diffEventsApi
      .list(event.DatabaseID, { tableName: event.TableName, rowKey: event.RowPrimaryKey, limit: LIMIT })
      .then((page) => {
        setEvents(page.events)
        setTotal(page.total)
      })
      .catch((err) => setError(err instanceof Error ? err.message : String(err)))
  }, [event])

  return (
    <Modal open onClose={onClose} title={t('rowHistory.rowHistoryTitle')} width="max-w-2xl">
      <p className="mb-3 break-all text-sm text-muted-foreground">
        {labels?.table || event.TableName} · <span className="font-mono text-xs">{readableRowKey(event.RowPrimaryKey)}</span>
      </p>
      {error ? (
        <p role="alert" className="text-sm text-diff-delete">{error}</p>
      ) : events === null ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : events.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('rowHistory.rowHistoryEmpty')}</p>
      ) : (
        <ol className="space-y-2">
          {events.map((e) => (
            <li key={e.ID} className="rounded-md border border-border p-2.5">
              <p className="mb-1 flex justify-between gap-2 text-xs">
                <span className="font-medium text-foreground">{e.ChangeType}</span>
                <span className="text-muted-foreground">{new Date(e.DetectedAt).toLocaleString()}</span>
              </p>
              <ChangeValues event={e} columnLabels={labels?.columns} />
            </li>
          ))}
        </ol>
      )}
      {total > LIMIT && <p className="mt-2 text-xs text-muted-foreground">{t('rowHistory.rowHistoryMore', { count: LIMIT })}</p>}
    </Modal>
  )
}
