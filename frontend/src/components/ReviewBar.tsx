// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CheckCircle2, MessageSquare, RotateCcw } from 'lucide-react'
import { reviewApi, type EventComment, type ReviewPatch } from '@/api/review'
import { ApiError } from '@/api/client'
import { cn } from '@/lib/utils'

export interface ReviewState {
  ReviewStatus?: 'open' | 'acknowledged'
  Assignee?: string
  TicketRef?: string
  AcknowledgedBy?: string
  CommentCount?: number
}

interface Props {
  eventId: string
  review: ReviewState
  canEdit: boolean
  assignable: string[]
  // The signed-in username, so a local update can show who acted before the next refetch.
  me: string
  onChange: (patch: ReviewState) => void
}

// Only http(s) ticket references become links: a ticket field is free text
// typed by a user, and a `javascript:` URL in an href would be script execution.
function ticketHref(ref: string): string | null {
  return /^https?:\/\//i.test(ref) ? ref : null
}

export default function ReviewBar({ eventId, review, canEdit, assignable, me, onChange }: Props) {
  const { t } = useTranslation()
  const acknowledged = review.ReviewStatus === 'acknowledged'
  const [ticket, setTicket] = useState(review.TicketRef ?? '')
  const [open, setOpen] = useState(false)
  const [comments, setComments] = useState<EventComment[] | null>(null)
  const [draft, setDraft] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function apply(patch: ReviewPatch, local: ReviewState) {
    setError(null)
    setBusy(true)
    try {
      await reviewApi.update(eventId, patch)
      onChange(local)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('review.failed'))
    } finally {
      setBusy(false)
    }
  }

  async function toggleComments() {
    const next = !open
    setOpen(next)
    if (next && comments === null) {
      try {
        setComments(await reviewApi.comments(eventId))
      } catch {
        setComments([])
      }
    }
  }

  async function addComment() {
    const body = draft.trim()
    if (!body) return
    setError(null)
    try {
      const c = await reviewApi.addComment(eventId, body)
      setComments((cs) => [...(cs ?? []), c])
      setDraft('')
      onChange({ CommentCount: (review.CommentCount ?? 0) + 1 })
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('review.failed'))
    }
  }

  const href = review.TicketRef ? ticketHref(review.TicketRef) : null
  const count = review.CommentCount ?? 0

  return (
    <div className="mt-2 border-t border-border pt-2 text-xs">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
        <span
          className={cn(
            'inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-[10px] font-semibold uppercase',
            acknowledged ? 'bg-diff-insert-bg text-diff-insert' : 'bg-muted text-muted-foreground',
          )}
        >
          {acknowledged && <CheckCircle2 size={10} />}
          {acknowledged ? t('review.acknowledgedBy', { user: review.AcknowledgedBy || '—' }) : t('review.open')}
        </span>

        {canEdit ? (
          <label className="flex items-center gap-1 text-muted-foreground">
            {t('review.assignee')}
            <select
              value={review.Assignee ?? ''}
              disabled={busy}
              onChange={(e) => apply({ assignee: e.target.value }, { Assignee: e.target.value })}
              className="rounded border border-border bg-background px-1 py-0.5 text-xs text-foreground"
            >
              <option value="">{t('review.unassigned')}</option>
              {assignable.map((u) => (
                <option key={u} value={u}>
                  {u}
                </option>
              ))}
            </select>
          </label>
        ) : review.Assignee ? (
          <span className="text-muted-foreground">
            {t('review.assignee')} <span className="text-foreground">{review.Assignee}</span>
          </span>
        ) : null}

        {canEdit ? (
          <label className="flex items-center gap-1 text-muted-foreground">
            {t('review.ticket')}
            <input
              value={ticket}
              maxLength={200}
              placeholder={t('review.ticketPlaceholder')}
              onChange={(e) => setTicket(e.target.value)}
              onBlur={() => ticket.trim() !== (review.TicketRef ?? '') && apply({ ticket_ref: ticket }, { TicketRef: ticket.trim() })}
              onKeyDown={(e) => e.key === 'Enter' && (e.target as HTMLInputElement).blur()}
              className="w-36 rounded border border-border bg-background px-1.5 py-0.5 text-xs text-foreground"
            />
          </label>
        ) : review.TicketRef ? (
          <span className="text-muted-foreground">
            {t('review.ticket')}{' '}
            {href ? (
              <a href={href} target="_blank" rel="noopener noreferrer" className="text-primary hover:underline">
                {review.TicketRef}
              </a>
            ) : (
              <span className="text-foreground">{review.TicketRef}</span>
            )}
          </span>
        ) : null}

        <button onClick={toggleComments} className="flex items-center gap-1 text-muted-foreground hover:text-foreground" aria-expanded={open}>
          <MessageSquare size={12} /> {t('review.comments', { count })}
        </button>

        {canEdit && (
          <button
            onClick={() => apply(
                { status: acknowledged ? 'open' : 'acknowledged' },
                acknowledged ? { ReviewStatus: 'open', AcknowledgedBy: '' } : { ReviewStatus: 'acknowledged', AcknowledgedBy: me },
              )}
            disabled={busy}
            className="ml-auto flex items-center gap-1 rounded-md border border-border px-2 py-0.5 text-xs font-medium text-foreground hover:bg-muted disabled:opacity-50"
          >
            {acknowledged ? <RotateCcw size={11} /> : <CheckCircle2 size={11} />}
            {acknowledged ? t('review.reopen') : t('review.acknowledge')}
          </button>
        )}
      </div>

      {error && <p className="mt-1.5 text-diff-delete">{error}</p>}

      {open && (
        <div className="mt-2 space-y-1.5">
          {comments === null ? (
            <p className="text-muted-foreground">{t('common.loading')}</p>
          ) : comments.length === 0 ? (
            <p className="text-muted-foreground">{t('review.noComments')}</p>
          ) : (
            <ul className="space-y-1">
              {comments.map((c) => (
                <li key={c.id} className="rounded bg-muted px-2 py-1">
                  <span className="font-medium text-foreground">{c.author}</span>{' '}
                  <span className="text-muted-foreground">{new Date(c.created_at).toLocaleString()}</span>
                  <p className="whitespace-pre-wrap break-words text-foreground">{c.body}</p>
                </li>
              ))}
            </ul>
          )}
          {canEdit && (
            <div className="flex gap-2">
              <input
                value={draft}
                maxLength={2000}
                onChange={(e) => setDraft(e.target.value)}
                onKeyDown={(e) => e.key === 'Enter' && addComment()}
                placeholder={t('review.commentPlaceholder')}
                aria-label={t('review.commentPlaceholder')}
                className="flex-1 rounded border border-border bg-background px-2 py-1 text-xs text-foreground"
              />
              <button onClick={addComment} disabled={!draft.trim()} className="rounded-md bg-primary px-2.5 py-1 text-xs font-medium text-primary-foreground disabled:opacity-50">
                {t('review.addComment')}
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
