// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, useState, type FormEvent, type ChangeEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { X, Sparkles, Send, Loader2, History, Plus, Paperclip, Trash2, FileText, Pencil, Check, FileWarning } from 'lucide-react'
import { aiApi, type AIConversation, type AIMessage, type AIAttachment } from '@/api/ai'
import { ApiError } from '@/api/client'
import { useLatest } from '@/hooks/useLatest'
import { cn } from '@/lib/utils'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import MessageContent from './MessageContent'

export default function CopilotDrawer({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const [conversations, setConversations] = useState<AIConversation[]>([])
  const [conversationId, setConversationId] = useState<string | null>(null)
  const [messages, setMessages] = useState<AIMessage[]>([])
  const [attachments, setAttachments] = useState<AIAttachment[]>([])
  const [question, setQuestion] = useState('')
  // A question in a new conversation is on its way: the conversation has no id yet.
  const [starting, setStarting] = useState(false)
  // The answers being written, by conversation: the text so far, shown live and then replaced by
  // the saved message. An answer goes on when another conversation is opened.
  const [answering, setAnswering] = useState<Record<string, string>>({})
  const aborts = useRef(new Map<string, AbortController>())
  const streamText = (conversationId && answering[conversationId]) || ''
  const answeringHere = conversationId !== null && conversationId in answering
  const asking = starting || answeringHere
  // What is on screen now, for answers that arrive later: `views` counts every change of it.
  const shown = useRef<string | null>(null)
  const views = useRef(0)
  const finished = useRef(0)
  const beginLoad = useLatest()
  const [uploading, setUploading] = useState(false)
  const [showHistory, setShowHistory] = useState(false)
  const [renamingId, setRenamingId] = useState<string | null>(null)
  const [pendingDelete, setPendingDelete] = useState<AIConversation | null>(null)
  const [renameValue, setRenameValue] = useState('')
  const [error, setError] = useState<string | null>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const scrollRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const view = views.current
    aiApi
      .listConversations()
      .then((list) => {
        setConversations(list)
        if (list.length > 0 && !shown.current && view === views.current) {
          loadConversation(list[0].id)
        }
      })
      .catch(() => {})
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  useEffect(() => {
    scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight, behavior: 'smooth' })
  }, [messages, asking, streamText])

  function show(id: string | null, messages: AIMessage[], attachments: AIAttachment[]) {
    views.current++
    shown.current = id
    setConversationId(id)
    setMessages(messages)
    setAttachments(attachments)
    setStarting(false)
    setError(null)
    setShowHistory(false)
  }

  async function loadConversation(id: string) {
    const isLatest = beginLoad()
    setError(null)
    try {
      let before: number
      let detail
      do {
        before = finished.current
        detail = await aiApi.getConversation(id)
      } while (before !== finished.current) // an answer was saved meanwhile and may be missing
      if (isLatest()) show(detail.id, detail.messages, detail.attachments)
    } catch {
      if (isLatest()) setError(t('ai.loadFailed'))
    }
  }

  function startNewConversation() {
    beginLoad() // a conversation still being opened must not replace the new one
    show(null, [], [])
  }

  async function handleDeleteConversation(id: string) {
    setPendingDelete(null)
    try {
      await aiApi.deleteConversation(id)
      aborts.current.get(id)?.abort()
      setConversations((c) => c.filter((x) => x.id !== id))
      if (shown.current === id) startNewConversation()
    } catch {
      setError(t('ai.deleteFailed'))
    }
  }

  function startRename(c: AIConversation) {
    setRenamingId(c.id)
    setRenameValue(c.title || t('ai.untitledConversation'))
  }

  async function commitRename(id: string) {
    const title = renameValue.trim()
    setRenamingId(null)
    if (!title) return
    try {
      await aiApi.renameConversation(id, title)
      setConversations((cs) => cs.map((c) => (c.id === id ? { ...c, title } : c)))
    } catch {
      setError(t('ai.renameFailed'))
    }
  }

  async function ensureConversation(): Promise<string> {
    if (conversationId) return conversationId
    const view = views.current
    const { id } = await aiApi.createConversation()
    if (view === views.current) {
      shown.current = id
      setConversationId(id)
    }
    setConversations((c) => [{ id, title: '', created_at: new Date().toISOString(), updated_at: new Date().toISOString() }, ...c])
    return id
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    const q = question.trim()
    if (!q || asking) return
    const view = views.current
    setError(null)
    setQuestion('')
    setStarting(true)
    setMessages((m) => [...m, { id: `pending-${Date.now()}`, role: 'user', content: q, created_at: new Date().toISOString() }])
    let id: string
    try {
      id = await ensureConversation()
    } catch (err) {
      if (view === views.current) {
        setStarting(false)
        setError(err instanceof ApiError ? err.message : t('ai.askFailed'))
      }
      return
    }
    const controller = new AbortController()
    aborts.current.set(id, controller)
    setAnswering((a) => ({ ...a, [id]: '' }))
    if (view === views.current) setStarting(false)
    let failure: string | null = null
    let answer = { message_id: '', answer: '' }
    try {
      answer = await aiApi.sendMessageStream(id, q, i18n.language, (piece) => setAnswering((a) => ({ ...a, [id]: a[id] + piece })), controller.signal)
    } catch (err) {
      if (controller.signal.aborted) {
        failure = t('ai.stopped')
      } else if (err instanceof ApiError && err.status === 0) {
        failure = t('ai.interrupted')
      } else {
        failure = err instanceof ApiError ? err.message : t('ai.askFailed')
      }
    }
    finished.current++
    aborts.current.delete(id)
    setAnswering((a) => Object.fromEntries(Object.entries(a).filter(([key]) => key !== id)))
    if (failure === null) aiApi.listConversations().then(setConversations).catch(() => {})
    if (shown.current !== id) return // it is saved, and there when its conversation is opened
    if (failure !== null) setError(failure)
    else setMessages((m) => (m.some((x) => x.id === answer.message_id) ? m : [...m, { id: answer.message_id, role: 'assistant', content: answer.answer, created_at: new Date().toISOString() }]))
  }

  function handleStop() {
    if (conversationId) aborts.current.get(conversationId)?.abort()
  }

  async function handleFileSelected(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file) return
    setError(null)
    setUploading(true)
    const view = views.current
    let id = conversationId
    try {
      id = await ensureConversation()
      const attachment = await aiApi.uploadAttachment(id, file)
      if (shown.current === id) setAttachments((a) => [...a, attachment])
    } catch (err) {
      if (id ? shown.current !== id : view !== views.current) return // its conversation is not on screen
      if (err instanceof ApiError && err.status === 413) {
        setError(t('ai.fileTooLarge'))
      } else {
        setError(t('ai.uploadFailed'))
      }
    } finally {
      setUploading(false)
    }
  }

  // Esc closes the panel, like any dialog-ish surface.
  useEffect(() => {
    if (!open) return
    // Esc in the delete question only answers that question.
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && !pendingDelete && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, onClose, pendingDelete])

  return (
    <>
    <aside
      aria-label={t('ai.copilotTitle')}
      // Closed = off-screen AND inert: otherwise its controls stay in the tab
      // order and the screen-reader tree while invisible.
      inert={!open}
      className={cn(
        'fixed inset-y-0 right-0 z-50 flex flex-col border-l border-border bg-card transition-all',
        // no shadow while closed: it would show as a grey band at the window edge
        open ? 'translate-x-0 shadow-xl' : 'invisible translate-x-full',
        showHistory ? 'w-full sm:w-[36rem]' : 'w-full sm:w-96', 'max-w-full',
      )}
    >
      <div className="flex items-center justify-between border-b border-border px-4 py-3">
        <div className="flex items-center gap-2">
          <Sparkles size={16} className="text-primary" />
          <h2 className="text-sm font-semibold text-foreground">{t('ai.copilotTitle')}</h2>
        </div>
        <div className="flex items-center gap-1">
          <button
            onClick={startNewConversation}
            title={t('ai.newConversation')}
            aria-label={t('ai.newConversation')}
            className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
          >
            <Plus size={16} />
          </button>
          <button
            onClick={() => setShowHistory((v) => !v)}
            title={t('ai.history')}
            aria-label={t('ai.history')}
            aria-expanded={showHistory}
            className={cn('rounded-md p-1.5 hover:bg-muted', showHistory ? 'text-primary' : 'text-muted-foreground hover:text-foreground')}
          >
            <History size={16} />
          </button>
          <button onClick={onClose} aria-label={t('ai.close')} title={t('ai.close')} className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground">
            <X size={16} />
          </button>
        </div>
      </div>

      <div className="flex min-h-0 flex-1">
        {showHistory && (
          <div className="w-44 shrink-0 overflow-y-auto border-r border-border">
            {conversations.length === 0 ? (
              <p className="p-3 text-xs text-muted-foreground">{t('ai.noConversationsYet')}</p>
            ) : (
              conversations.map((c) =>
                renamingId === c.id ? (
                  <div key={c.id} className="flex items-center gap-1 border-b border-border/50 px-3 py-2">
                    <input
                      autoFocus
                      value={renameValue}
                      onChange={(e) => setRenameValue(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') commitRename(c.id)
                        if (e.key === 'Escape') setRenamingId(null)
                      }}
                      onBlur={() => commitRename(c.id)}
                      className="min-w-0 flex-1 rounded border border-border bg-background px-1 py-0.5 text-xs outline-none ring-primary/40 focus:ring-1"
                    />
                    <Check size={12} className="shrink-0 cursor-pointer text-primary" aria-hidden="true" onMouseDown={() => commitRename(c.id)} />
                  </div>
                ) : (
                  <div
                    key={c.id}
                    className={cn(
                      'flex w-full items-start justify-between gap-1 border-b border-border/50 pl-3 pr-1 text-xs hover:bg-muted',
                      c.id === conversationId && 'bg-muted',
                    )}
                  >
                    <button onClick={() => loadConversation(c.id)} aria-current={c.id === conversationId ? 'true' : undefined} className="min-w-0 flex-1 py-2 text-left text-foreground">
                      <span className="line-clamp-2">{c.title || t('ai.untitledConversation')}</span>
                    </button>
                    {/* Real buttons, always visible: hover-only icons do not exist for touch and keyboard users. */}
                    <div className="flex shrink-0 items-center py-1">
                      <button onClick={() => startRename(c)} aria-label={t('ai.rename', { name: c.title || t('ai.untitledConversation') })} className="rounded p-1.5 text-muted-foreground hover:text-primary">
                        <Pencil size={12} />
                      </button>
                      <button onClick={() => setPendingDelete(c)} aria-label={t('ai.delete', { name: c.title || t('ai.untitledConversation') })} className="rounded p-1.5 text-muted-foreground hover:text-diff-delete">
                        <Trash2 size={12} />
                      </button>
                    </div>
                  </div>
                ),
              )
            )}
          </div>
        )}

        <div className="flex min-w-0 flex-1 flex-col">
          <div ref={scrollRef} className="flex-1 space-y-3 overflow-y-auto p-4">
            {messages.length === 0 && <p className="text-sm text-muted-foreground">{t('ai.emptyHint')}</p>}
            {messages.map((m) => (
              <div
                key={m.id}
                className={cn(
                  'max-w-[92%] rounded-md px-3 py-2 text-sm',
                  m.role === 'user' ? 'ml-auto bg-primary text-primary-foreground' : 'bg-muted text-foreground',
                )}
              >
                {m.role === 'assistant' ? <MessageContent text={m.content} /> : <span className="whitespace-pre-wrap">{m.content}</span>}
              </div>
            ))}
            {asking && streamText && (
              <div className="max-w-[92%] rounded-md bg-muted px-3 py-2 text-sm text-foreground" aria-live="polite" aria-busy="true">
                <MessageContent text={streamText} />
                <span className="ml-0.5 inline-block h-3.5 w-1.5 animate-pulse bg-foreground align-middle" aria-hidden="true" />
              </div>
            )}
            {asking && (
              <div className="flex items-center gap-2 text-xs text-muted-foreground">
                <Loader2 size={12} className="animate-spin" /> {streamText ? t('ai.writing') : t('ai.thinking')}
                {answeringHere && (
                  <button type="button" onClick={handleStop} className="rounded border border-border px-1.5 py-0.5 text-[11px] hover:bg-muted hover:text-foreground">
                    {t('ai.stop')}
                  </button>
                )}
              </div>
            )}
            {error && <div role="alert" className="rounded-md bg-diff-delete-bg px-3 py-2 text-xs text-diff-delete">{error}</div>}
          </div>

          {attachments.length > 0 && (
            <div className="flex flex-wrap gap-1.5 border-t border-border px-3 py-2">
              {attachments.map((a) => (
                <span
                  key={a.id}
                  title={a.readable ? t('ai.attachmentReadable') : t('ai.attachmentNotReadable')}
                  className={cn(
                    'flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px]',
                    a.readable ? 'bg-muted text-muted-foreground' : 'bg-diff-update-bg text-diff-update',
                  )}
                >
                  {a.readable ? <FileText size={11} /> : <FileWarning size={11} />}
                  {a.filename}
                </span>
              ))}
            </div>
          )}

          <form onSubmit={handleSubmit} className="flex items-center gap-2 border-t border-border p-3">
            <input ref={fileInputRef} type="file" className="hidden" onChange={handleFileSelected} />
            <button
              type="button"
              onClick={() => fileInputRef.current?.click()}
              disabled={uploading}
              title={t('ai.attachFile')}
              aria-label={t('ai.attachFile')}
              className="shrink-0 rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-50"
            >
              {uploading ? <Loader2 size={16} className="animate-spin" /> : <Paperclip size={16} />}
            </button>
            <input
              aria-label={t('ai.askPlaceholder')}
              value={question}
              onChange={(e) => setQuestion(e.target.value)}
              placeholder={t('ai.askPlaceholder')}
              className="min-w-0 flex-1 rounded-md border border-border bg-background px-3 py-1.5 text-sm outline-none ring-primary/40 focus:ring-2"
            />
            <button
              type="submit"
              aria-label={t('ai.send')}
              title={t('ai.send')}
              disabled={asking || !question.trim()}
              className="shrink-0 rounded-md bg-primary p-1.5 text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              <Send size={16} />
            </button>
          </form>
        </div>
      </div>
    </aside>
    <ConfirmDialog
      open={pendingDelete !== null}
      danger
      title={t('ai.deleteTitle')}
      message={t('ai.deleteConfirm', { name: pendingDelete?.title || t('ai.untitledConversation') })}
      confirmLabel={t('common.delete')}
      onConfirm={() => pendingDelete && handleDeleteConversation(pendingDelete.id)}
      onCancel={() => setPendingDelete(null)}
    />
    </>
  )
}
