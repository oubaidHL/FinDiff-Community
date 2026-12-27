// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import type { DumpJob } from '@/api/dumps'
import { useJobStream } from '@/hooks/useJobStream'
import { formatDuration } from '@/lib/dumpUtils'
import { cn } from '@/lib/utils'
import { ProgressBar, StatusChip } from './ui'

const levelClass: Record<string, string> = {
  info: 'text-foreground',
  warn: 'text-diff-update',
  error: 'text-diff-delete',
}

// Live view of one job: progress plus every log line, following the stream.
export default function JobLogPanel({ job, onClose, onFinished }: { job: DumpJob; onClose: () => void; onFinished: () => void }) {
  const { t } = useTranslation()
  const stream = useJobStream(job.id)
  const status = stream.status ?? job.status
  const progress = stream.progress ?? job
  const boxRef = useRef<HTMLDivElement>(null)
  const [follow, setFollow] = useState(true)

  // Tell the page when the job reaches a final state so its list refreshes.
  const finished = status === 'succeeded' || status === 'failed' || status === 'cancelled'
  useEffect(() => {
    if (finished && stream.job) onFinished()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [finished, stream.job?.id])

  useEffect(() => {
    if (follow && boxRef.current) boxRef.current.scrollTop = boxRef.current.scrollHeight
  }, [stream.logs, follow])

  const rows = 'rows_done' in progress ? progress.rows_done : 0
  const running = status === 'running' || status === 'queued'

  return (
    <section aria-label={t('dumps.logs.title')} className="rounded-lg border border-border bg-card">
      <div className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3">
        <h2 className="text-sm font-semibold text-foreground">{t('dumps.logs.title')}</h2>
        <span className="text-xs text-muted-foreground">
          {t(`dumps.kind.${job.kind}`)} · {job.database_name || '—'}
        </span>
        <StatusChip status={status} />
        <span className="text-xs text-muted-foreground" aria-live="off">
          {formatDuration(job.started_at ?? job.created_at, stream.job?.finished_at ?? job.finished_at, Date.now())}
        </span>
        {running && (
          <span className={cn('text-xs', stream.connected ? 'text-diff-insert' : 'text-muted-foreground')}>
            {stream.connected ? t('dumps.logs.live') : t('dumps.logs.reconnecting')}
          </span>
        )}
        <label className="ml-auto flex items-center gap-1.5 text-xs text-muted-foreground">
          <input type="checkbox" checked={follow} onChange={(e) => setFollow(e.target.checked)} />
          {t('dumps.logs.follow')}
        </label>
        <button onClick={onClose} aria-label={t('common.close')} className="rounded-md p-1 text-muted-foreground hover:bg-muted hover:text-foreground">
          <X size={16} />
        </button>
      </div>

      <div className="space-y-2 border-b border-border px-4 py-3">
        <ProgressBar job={{ status, tables_done: progress.tables_done, tables_total: progress.tables_total }} label={t('dumps.progress')} />
        <p className="text-xs text-muted-foreground">
          {t('dumps.progressText', { done: progress.tables_done, total: progress.tables_total, rows: rows.toLocaleString() })}
          {'current_table' in progress && progress.current_table ? ` · ${progress.current_table}` : ''}
        </p>
      </div>

      {/* role="log" announces new lines politely; focusable so keyboard users can scroll it. */}
      <div
        ref={boxRef}
        role="log"
        aria-live="off"
        aria-label={t('dumps.logs.lines')}
        tabIndex={0}
        className="max-h-72 overflow-auto bg-background px-4 py-3 font-mono text-xs leading-relaxed outline-none focus-visible:ring-2 focus-visible:ring-primary/40"
      >
        {stream.logs.length === 0 ? (
          <p className="text-muted-foreground">{t('dumps.logs.empty')}</p>
        ) : (
          stream.logs.map((l) => (
            <div key={l.seq} className={cn('whitespace-pre-wrap break-words', levelClass[l.level] ?? 'text-foreground')}>
              <span className="mr-2 text-muted-foreground">{new Date(l.ts).toLocaleTimeString()}</span>
              {l.level !== 'info' && <span className="mr-1 font-semibold uppercase">{l.level}</span>}
              {l.message}
            </div>
          ))
        )}
      </div>
    </section>
  )
}
