// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BellOff, CheckCircle2, TriangleAlert } from 'lucide-react'
import { statisticsApi, type StatsFinding, type StatsView } from '@/api/statistics'
import { ApiError } from '@/api/client'
import { ErrorNote } from '@/components/dumps/ui'
import { snoozeOf } from '@/lib/statistics'

const when = (iso: string) => new Date(iso).toLocaleString()

export default function Problems({ databaseId, view, canEdit, onChange }: { databaseId: string; view: StatsView; canEdit: boolean; onChange: () => void }) {
  const { t } = useTranslation()
  const [error, setError] = useState<string | null>(null)

  async function act(work: Promise<unknown>) {
    setError(null)
    try {
      await work
      onChange()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('statistics.actionFailed'))
    }
  }

  const state = (f: StatsFinding) => {
    const snooze = snoozeOf(f, view.silences)
    if (snooze) return t('statistics.snoozed', { when: when(snooze.until) })
    if (f.alerted_at) return t('statistics.alerted', { when: when(f.alerted_at) })
    return t('statistics.alertAfter', { when: when(f.alert_after) })
  }

  return (
    <section className="rounded-lg border border-border bg-card" aria-labelledby="stats-problems">
      <div className="border-b border-border px-4 py-3">
        <h2 id="stats-problems" className="text-sm font-semibold text-foreground">{t('statistics.problems')}{view.findings.length > 0 && ` (${view.findings.length})`}</h2>
        <p className="mt-0.5 text-xs text-muted-foreground">{t('statistics.problemsHelp')}</p>
      </div>
      <div className="space-y-3 px-4 py-4">
        <ErrorNote message={error} />
        {view.findings.length === 0 ? (
          <p className="flex items-center gap-2 rounded-md bg-diff-insert-bg px-3 py-2 text-sm text-diff-insert">
            <CheckCircle2 size={14} className="shrink-0" aria-hidden="true" />
            {t('statistics.noProblems')}
          </p>
        ) : (
          <ul className="max-h-[32rem] divide-y divide-border overflow-y-auto" tabIndex={0} aria-label={t('statistics.problems')}>
            {view.findings.map((f) => {
              const kind = t(`statistics.kind.${f.kind}`, { defaultValue: f.kind })
              const subject = f.subject || t('statistics.wholeDatabase')
              return (
                <li key={f.key} className="flex items-start gap-3 py-3 first:pt-0 last:pb-0">
                  <TriangleAlert size={16} className="mt-0.5 shrink-0 text-diff-update" aria-hidden="true" />
                  <div className="min-w-0 flex-1 text-sm">
                    <p className="flex flex-wrap items-baseline gap-x-2">
                      <span className="font-medium text-foreground">{kind}</span>
                      <span className="break-all font-mono text-xs text-muted-foreground">{subject}</span>
                    </p>
                    <p className="mt-1 break-words text-foreground"><span className="text-muted-foreground">{t('statistics.seen')}: </span>{f.seen}</p>
                    <p className="break-words text-foreground"><span className="text-muted-foreground">{t('statistics.expected')}: </span>{f.expected}</p>
                    <p className="mt-1 text-xs text-muted-foreground">{t('statistics.since', { when: when(f.first_seen_at) })} · {state(f)}</p>
                  </div>
                  {canEdit && !snoozeOf(f, view.silences) && (
                    <select
                      value=""
                      aria-label={t('statistics.snoozeFor', { what: `${kind}, ${subject}` })}
                      onChange={(e) => act(statisticsApi.snooze(databaseId, f.kind, f.subject, Number(e.target.value) * 24))}
                      className="shrink-0 rounded-md border border-border bg-background px-2 py-1 text-xs text-foreground outline-none ring-primary/40 focus:ring-2"
                    >
                      <option value="" disabled>{t('statistics.snooze')}</option>
                      {[1, 7, 30].map((d) => <option key={d} value={d}>{t('statistics.snoozeDays', { count: d })}</option>)}
                    </select>
                  )}
                </li>
              )
            })}
          </ul>
        )}
        {view.silences.length > 0 && (
          <div>
            <h3 className="mb-1.5 text-xs font-medium text-muted-foreground">{t('statistics.snoozes')}</h3>
            <ul className="space-y-1.5 text-sm">
              {view.silences.map((s) => (
                <li key={s.id} className="flex flex-wrap items-center gap-x-2 gap-y-1">
                  <BellOff size={13} className="text-muted-foreground" aria-hidden="true" />
                  <span className="text-foreground">{s.kind ? t(`statistics.kind.${s.kind}`, { defaultValue: s.kind }) : t('statistics.anyKind')}</span>
                  <span className="break-all font-mono text-xs text-muted-foreground">{s.subject || t('statistics.wholeDatabase')}</span>
                  <span className="text-xs text-muted-foreground">{t('statistics.snoozedBy', { when: when(s.until), who: s.created_by })}</span>
                  {canEdit && (
                    <button onClick={() => act(statisticsApi.wake(s.id))} className="rounded-md px-2 py-0.5 text-xs font-medium text-primary hover:bg-muted">{t('statistics.wake')}</button>
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>
    </section>
  )
}
