// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Loader2, Save, Send, Eye } from 'lucide-react'
import { aiSummaryApi, type AISummaryConfig } from '@/api/settings'
import { ApiError } from '@/api/client'
import { useDatabases } from '@/components/layout/DatabaseSelect'
import MessageContent from '@/components/ai-copilot/MessageContent'
import { cn } from '@/lib/utils'

const inputClass = 'rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2'

export default function AISummarySection() {
  const { t } = useTranslation()
  const { databases } = useDatabases()
  const [cfg, setCfg] = useState<AISummaryConfig | null>(null)
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)
  const [dbId, setDbId] = useState('')
  const [busy, setBusy] = useState<'preview' | 'send' | null>(null)
  const [result, setResult] = useState<string | null>(null)
  const [note, setNote] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    aiSummaryApi.get().then(setCfg).catch(() => setError(t('aiSummary.loadFailed')))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  useEffect(() => {
    if (!dbId && databases.length > 0) setDbId(databases[0].id)
  }, [databases, dbId])

  if (!cfg) return null

  function patch(p: Partial<AISummaryConfig>) {
    setSaved(false)
    setCfg((c) => (c ? { ...c, ...p } : c))
  }

  async function save() {
    if (!cfg) return
    setSaving(true)
    setError(null)
    try {
      await aiSummaryApi.save(cfg)
      setSaved(true)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('aiSummary.saveFailed'))
    } finally {
      setSaving(false)
    }
  }

  async function run(send: boolean) {
    setBusy(send ? 'send' : 'preview')
    setError(null)
    setResult(null)
    setNote(null)
    try {
      const r = await aiSummaryApi.preview(dbId, send)
      if (r.nothing_to_report) setNote(t('aiSummary.nothingToReport'))
      else {
        setResult(r.summary)
        if (send) setNote(t('aiSummary.sentNote'))
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('aiSummary.runFailed'))
    } finally {
      setBusy(null)
    }
  }

  return (
    <section className="rounded-md border border-border bg-card p-5" aria-labelledby="ai-summary-title">
      <h2 id="ai-summary-title" className="text-sm font-semibold text-foreground">{t('aiSummary.title')}</h2>
      <p className="mb-4 text-xs text-muted-foreground">{t('aiSummary.description')}</p>

      <div className="space-y-3">
        <label className="flex items-center gap-2 text-sm text-foreground">
          <input type="checkbox" checked={cfg.enabled} onChange={(e) => patch({ enabled: e.target.checked })} />
          {t('aiSummary.enable')}
        </label>

        <div>
          <label className="flex items-center gap-2 text-sm text-foreground">
            <input type="checkbox" checked={cfg.include_values} onChange={(e) => patch({ include_values: e.target.checked })} />
            {t('aiSummary.includeValues')}
          </label>
          <p className={cn('mt-1 ml-6 text-xs', cfg.include_values ? 'text-diff-update' : 'text-muted-foreground')}>
            {cfg.include_values ? t('aiSummary.valuesOnWarning') : t('aiSummary.valuesOffHint')}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-4">
          <label className="flex items-center gap-2 text-sm text-muted-foreground">
            {t('aiSummary.language')}
            <select value={cfg.language} onChange={(e) => patch({ language: e.target.value as 'en' | 'fr' })} className={inputClass}>
              <option value="en">English</option>
              <option value="fr">Français</option>
            </select>
          </label>
          <label className="flex items-center gap-2 text-sm text-muted-foreground">
            {t('aiSummary.sendAt')}
            <select value={cfg.hour} onChange={(e) => patch({ hour: Number(e.target.value) })} className={inputClass}>
              {Array.from({ length: 24 }, (_, h) => (
                <option key={h} value={h}>{String(h).padStart(2, '0')}:00</option>
              ))}
            </select>
          </label>
        </div>
        <p className="text-xs text-muted-foreground">{t('aiSummary.deliveryHint')}</p>

        <div className="flex items-center gap-3">
          <button onClick={save} disabled={saving} className="flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-60">
            <Save size={14} /> {saving ? t('common.saving') : t('aiSummary.save')}
          </button>
          {saved && <span className="text-xs text-diff-insert">{t('aiSummary.saved')}</span>}
        </div>
      </div>

      <div className="mt-5 border-t border-border pt-4">
        <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{t('aiSummary.tryIt')}</h3>
        <div className="flex flex-wrap items-center gap-2">
          <select value={dbId} disabled={busy !== null} onChange={(e) => { setDbId(e.target.value); setResult(null); setNote(null) }} className={inputClass} aria-label={t('aiSummary.database')}>
            {databases.map((d) => (
              <option key={d.id} value={d.id}>{d.name}</option>
            ))}
          </select>
          <button onClick={() => run(false)} disabled={!dbId || busy !== null} className="flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm hover:bg-muted disabled:opacity-50">
            {busy === 'preview' ? <Loader2 size={14} className="animate-spin" /> : <Eye size={14} />} {t('aiSummary.preview')}
          </button>
          <button onClick={() => run(true)} disabled={!dbId || busy !== null} className="flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm hover:bg-muted disabled:opacity-50">
            {busy === 'send' ? <Loader2 size={14} className="animate-spin" /> : <Send size={14} />} {t('aiSummary.sendNow')}
          </button>
        </div>
        {error && <p className="mt-2 text-xs text-diff-delete">{error}</p>}
        {note && <p className="mt-2 text-xs text-muted-foreground">{note}</p>}
        {result && (
          <div className="mt-3 rounded-md bg-muted p-3 text-sm text-foreground" data-testid="summary-result">
            <MessageContent text={result} />
          </div>
        )}
      </div>
    </section>
  )
}
