// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { CheckCircle2, CircleHelp, CircleSlash, Clock, Loader2, XCircle } from 'lucide-react'
import type { RunStatus, StatsView } from '@/api/statistics'
import Pagination, { PAGE_SIZE_OPTIONS } from '@/components/ui/Pagination'
import { engineName } from '@/lib/format'
import { formatDuration, isFailedRun } from '@/lib/statistics'
import { cn } from '@/lib/utils'

const LOOK: Record<RunStatus, { icon: ReactNode; cls: string }> = {
  completed: { icon: <CheckCircle2 size={12} aria-hidden="true" />, cls: 'bg-diff-insert-bg text-diff-insert' },
  running: { icon: <Loader2 size={12} aria-hidden="true" />, cls: 'bg-diff-update-bg text-diff-update' },
  failed: { icon: <XCircle size={12} aria-hidden="true" />, cls: 'bg-diff-delete-bg text-diff-delete' },
  timed_out: { icon: <Clock size={12} aria-hidden="true" />, cls: 'bg-diff-delete-bg text-diff-delete' },
  stopped: { icon: <CircleSlash size={12} aria-hidden="true" />, cls: 'bg-diff-delete-bg text-diff-delete' },
  other: { icon: <CircleHelp size={12} aria-hidden="true" />, cls: 'bg-muted text-muted-foreground' },
}

export default function Runs({ engine, report }: { engine: string; report: NonNullable<StatsView['report']> }) {
  const { t } = useTranslation()
  const [onlyFailed, setOnlyFailed] = useState(false)
  const [page, setPage] = useState(0)
  const [pageSize, setPageSize] = useState<number>(PAGE_SIZE_OPTIONS[0])
  const runs = onlyFailed ? report.runs.filter(isFailedRun) : report.runs
  const current = Math.min(page, Math.max(0, Math.ceil(runs.length / pageSize) - 1))

  const nothing = engine !== 'oracle' ? t('statistics.runsUnsupported', { engine: engineName(engine) }) : onlyFailed ? t('statistics.noFailedRuns') : report.runs_known ? t('statistics.noRuns') : t('statistics.runsUnreadable')
  return (
    <section className="rounded-lg border border-border bg-card" aria-labelledby="stats-runs">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-3">
        <div>
          <h2 id="stats-runs" className="text-sm font-semibold text-foreground">{t('statistics.runs')}</h2>
          {engine === 'oracle' && <p className="mt-0.5 text-xs text-muted-foreground">{t('statistics.runsHelp')}</p>}
        </div>
        {report.runs.length > 0 && (
          <label className="flex items-center gap-2 text-sm text-foreground">
            <input type="checkbox" checked={onlyFailed} onChange={(e) => { setOnlyFailed(e.target.checked); setPage(0) }} />
            {t('statistics.onlyFailed')}
          </label>
        )}
      </div>
      <div className="px-4 py-4">
        {runs.length === 0 ? (
          <p className="text-sm text-muted-foreground">{nothing}</p>
        ) : (
          <>
            <div className="overflow-x-auto" tabIndex={0} role="group" aria-label={t('statistics.runs')}>
              <table className="w-full text-sm">
                <thead>
                  <tr className="text-left text-xs text-muted-foreground">
                    <th scope="col" className="pb-2 font-medium">{t('statistics.col.run')}</th>
                    <th scope="col" className="pb-2 font-medium">{t('statistics.col.status')}</th>
                    <th scope="col" className="pb-2 font-medium">{t('statistics.col.start')}</th>
                    <th scope="col" className="pb-2 text-right font-medium">{t('statistics.col.duration')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {runs.slice(current * pageSize, (current + 1) * pageSize).map((r) => (
                    <tr key={r.id}>
                      <td className="py-2 pr-4">
                        <span className="font-medium text-foreground">{r.name}</span> {r.target && <span className="font-mono text-xs text-foreground">{r.target}</span>}
                        <span className="block text-xs text-muted-foreground">
                          {t(`statistics.source.${r.source}`)}
                          {r.job && ` · ${t('statistics.byJob', { job: r.job })}`}
                        </span>
                        {r.error && <span className="mt-0.5 block max-w-2xl whitespace-pre-line break-words text-xs text-diff-delete">{r.error}</span>}
                      </td>
                      <td className="py-2 pr-4">
                        <span title={r.raw_status} className={cn('inline-flex items-center gap-1 whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium', LOOK[r.status].cls)}>
                          {LOOK[r.status].icon}
                          {t(`statistics.runStatus.${r.status}`)}
                        </span>
                      </td>
                      <td className="whitespace-nowrap py-2 pr-4 text-xs text-muted-foreground">{new Date(r.start).toLocaleString()}</td>
                      <td className="whitespace-nowrap py-2 text-right text-muted-foreground">{formatDuration(r.seconds)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {runs.length > PAGE_SIZE_OPTIONS[0] && <Pagination page={current} pageSize={pageSize} total={runs.length} onPageChange={setPage} onPageSizeChange={(s) => { setPageSize(s); setPage(0) }} />}
          </>
        )}
      </div>
    </section>
  )
}
