// SPDX-License-Identifier: AGPL-3.0-only

import { useTranslation } from 'react-i18next'
import { CheckCircle2, CircleSlash, Clock, XCircle } from 'lucide-react'
import type { RequestStatus } from '@/api/shareRequests'
import { cn } from '@/lib/utils'

// Text plus icon, never colour alone.
export default function RequestStatusChip({ status }: { status: RequestStatus }) {
  const { t } = useTranslation()
  const m = {
    pending: { icon: <Clock size={12} aria-hidden="true" />, cls: 'bg-diff-update-bg text-diff-update' },
    approved: { icon: <CheckCircle2 size={12} aria-hidden="true" />, cls: 'bg-diff-insert-bg text-diff-insert' },
    rejected: { icon: <XCircle size={12} aria-hidden="true" />, cls: 'bg-diff-delete-bg text-diff-delete' },
    cancelled: { icon: <CircleSlash size={12} aria-hidden="true" />, cls: 'bg-muted text-muted-foreground' },
  }[status]
  return (
    <span className={cn('inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium', m.cls)}>
      {m.icon}
      {t(`requests.status.${status}`)}
    </span>
  )
}
