// SPDX-License-Identifier: AGPL-3.0-only

import { useId, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { CheckCircle2, CircleSlash, Clock, Loader2, XCircle } from 'lucide-react'
import type { DumpKind, DumpStatus } from '@/api/dumps'
import { progressPercent } from '@/lib/dumpUtils'
import { cn } from '@/lib/utils'

export const inputClass =
  'w-full rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2'
export const btnSecondary = 'rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted disabled:opacity-50'
export const btnPrimary = 'rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50'
export const btnDanger = 'rounded-md bg-diff-delete px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50'

// Label wired to its control (clicking the label focuses the field; screen readers announce it).
export function Field({ label, hint, children }: { label: string; hint?: string; children: (id: string) => ReactNode }) {
  const id = useId()
  return (
    <div>
      <label htmlFor={id} className="mb-1.5 block text-xs font-medium text-muted-foreground">
        {label}
      </label>
      {children(id)}
      {hint && <p className="mt-1 text-xs text-muted-foreground">{hint}</p>}
    </div>
  )
}

export function ErrorNote({ message }: { message: string | null }) {
  if (!message) return null
  return (
    <p role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete">
      {message}
    </p>
  )
}

// Status is always text + icon, never colour alone.
export function StatusChip({ status }: { status: DumpStatus }) {
  const { t } = useTranslation()
  const map: Record<DumpStatus, { icon: ReactNode; cls: string }> = {
    queued: { icon: <Clock size={12} aria-hidden="true" />, cls: 'bg-muted text-muted-foreground' },
    running: { icon: <Loader2 size={12} className="animate-spin" aria-hidden="true" />, cls: 'bg-diff-update-bg text-diff-update' },
    succeeded: { icon: <CheckCircle2 size={12} aria-hidden="true" />, cls: 'bg-diff-insert-bg text-diff-insert' },
    failed: { icon: <XCircle size={12} aria-hidden="true" />, cls: 'bg-diff-delete-bg text-diff-delete' },
    cancelled: { icon: <CircleSlash size={12} aria-hidden="true" />, cls: 'bg-muted text-muted-foreground' },
  }
  const m = map[status]
  return (
    <span className={cn('inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium', m.cls)}>
      {m.icon}
      {t(`dumps.status.${status}`)}
    </span>
  )
}

export function KindBadge({ kind }: { kind: DumpKind }) {
  const { t } = useTranslation()
  return <span className="rounded border border-border px-1.5 py-0.5 text-xs font-medium text-foreground">{t(`dumps.kind.${kind}`)}</span>
}

export function ProgressBar({ job, label }: { job: { status: DumpStatus; tables_done: number; tables_total: number }; label: string }) {
  const pct = progressPercent(job)
  const failed = job.status === 'failed'
  return (
    <div
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={pct ?? undefined}
      aria-busy={job.status === 'running'}
      className="h-1.5 w-full overflow-hidden rounded-full bg-muted"
    >
      <div
        className={cn('h-full rounded-full', failed ? 'bg-diff-delete' : 'bg-primary', pct === null && job.status === 'running' && 'w-1/3 animate-pulse')}
        style={pct === null ? undefined : { width: `${pct}%` }}
      />
    </div>
  )
}
