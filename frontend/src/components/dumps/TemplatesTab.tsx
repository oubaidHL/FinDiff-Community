// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Copy, Pencil, Plus, ShieldCheck, Trash2 } from 'lucide-react'
import Modal from '@/components/ui/Modal'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import { anonApi, cleanAnon, type AnonRule, type AnonTemplate } from '@/api/anonymize'
import { ApiError } from '@/api/client'
import RulesEditor from './RulesEditor'
import { btnPrimary, btnSecondary, ErrorNote, Field, inputClass } from './ui'

interface Draft {
  id?: string
  name: string
  description: string
  rules: AnonRule[]
}

// Templates are reusable rule sets, picked when exporting or scheduling.
export default function TemplatesTab() {
  const { t } = useTranslation()
  const [list, setList] = useState<AnonTemplate[] | null>(null)
  const [kinds, setKinds] = useState<string[]>([])
  const [draft, setDraft] = useState<Draft | null>(null)
  const [pendingDelete, setPendingDelete] = useState<AnonTemplate | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    anonApi
      .templates()
      .then((r) => {
        setList(r.templates)
        setKinds(r.fake_kinds)
      })
      .catch(() => setError(t('dumps.anon.loadFailed')))
  }, [t])
  useEffect(load, [load])

  async function save() {
    if (!draft) return
    setBusy(true)
    setError(null)
    try {
      const rules = cleanAnon({ rules: draft.rules }).rules ?? []
      const input = { name: draft.name.trim(), description: draft.description.trim(), rules }
      if (draft.id) await anonApi.updateTemplate(draft.id, input)
      else await anonApi.createTemplate(input)
      setDraft(null)
      load()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.anon.saveFailed'))
    } finally {
      setBusy(false)
    }
  }

  async function remove(tp: AnonTemplate) {
    setPendingDelete(null)
    setError(null)
    try {
      await anonApi.deleteTemplate(tp.id)
      load()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('dumps.anon.saveFailed'))
    }
  }

  return (
    <div role="tabpanel" id="panel-templates" aria-labelledby="tab-templates" className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <p className="max-w-2xl text-sm text-muted-foreground">{t('dumps.anon.templatesIntro')}</p>
        <button className={`${btnPrimary} inline-flex shrink-0 items-center gap-1`} onClick={() => setDraft({ name: '', description: '', rules: [] })}>
          <Plus size={14} aria-hidden="true" />
          {t('dumps.anon.newTemplate')}
        </button>
      </div>
      <ErrorNote message={draft ? null : error} />
      {list === null ? (
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : (
        <ul className="grid gap-3 md:grid-cols-2">
          {list.map((tp) => (
            <li key={tp.id} className="min-w-0 rounded-lg border border-border bg-card p-4">
              <div className="flex items-start justify-between gap-2">
                <div>
                  <p className="flex items-center gap-1.5 font-medium text-foreground">
                    <ShieldCheck size={15} aria-hidden="true" />
                    {tp.name}
                  </p>
                  <p className="mt-0.5 text-xs text-muted-foreground">{tp.builtin ? t('dumps.anon.builtinNote') : tp.created_by}</p>
                </div>
                <div className="flex shrink-0">
                  <button className="rounded p-1.5 text-muted-foreground hover:bg-muted" aria-label={t('dumps.anon.copyTemplate', { name: tp.name })} title={t('dumps.anon.copy')} onClick={() => setDraft({ name: `${tp.name} (${t('dumps.anon.copy').toLowerCase()})`, description: tp.description, rules: tp.rules.map((r) => ({ ...r })) })}>
                    <Copy size={15} />
                  </button>
                  {!tp.builtin && (
                    <>
                      <button className="rounded p-1.5 text-muted-foreground hover:bg-muted" aria-label={t('dumps.anon.editTemplate', { name: tp.name })} onClick={() => setDraft({ id: tp.id, name: tp.name, description: tp.description, rules: tp.rules.map((r) => ({ ...r })) })}>
                        <Pencil size={15} />
                      </button>
                      <button className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-diff-delete" aria-label={t('dumps.anon.deleteTemplate', { name: tp.name })} onClick={() => setPendingDelete(tp)}>
                        <Trash2 size={15} />
                      </button>
                    </>
                  )}
                </div>
              </div>
              {tp.description && <p className="mt-2 text-sm text-muted-foreground">{tp.description}</p>}
              <p className="mt-2 text-xs text-muted-foreground">{t('dumps.anon.ruleCount', { count: tp.rules.length })}</p>
              <ul tabIndex={0} aria-label={t('dumps.anon.ruleCount', { count: tp.rules.length })} className="mt-1 max-h-32 space-y-0.5 overflow-auto text-xs">
                {tp.rules.map((r, i) => (
                  <li key={i} className="truncate text-muted-foreground" title={r.column}>
                    <code>{r.table ? `${r.table}.` : ''}{r.column}</code> → {t(`dumps.anon.actions.${r.action}`)}
                    {r.kind ? ` (${r.kind})` : ''}
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </ul>
      )}

      <ConfirmDialog
        open={pendingDelete !== null}
        danger
        title={t('dumps.anon.deleteTitle')}
        message={t('dumps.anon.deleteConfirm', { name: pendingDelete?.name ?? '' })}
        confirmLabel={t('common.delete')}
        onConfirm={() => pendingDelete && remove(pendingDelete)}
        onCancel={() => setPendingDelete(null)}
      />

      <Modal
        open={draft !== null}
        onClose={() => setDraft(null)}
        title={draft?.id ? t('dumps.anon.editTitle') : t('dumps.anon.newTemplate')}
        width="max-w-3xl"
        footer={
          <>
            <button className={btnSecondary} onClick={() => setDraft(null)}>
              {t('common.cancel')}
            </button>
            <button className={btnPrimary} disabled={busy || !draft?.name.trim() || !(draft?.rules ?? []).some((r) => r.column.trim())} onClick={save}>
              {busy ? t('common.saving') : t('common.save')}
            </button>
          </>
        }
      >
        {draft && (
          <div className="space-y-4">
            <Field label={t('dumps.anon.templateName')}>{(id) => <input id={id} value={draft.name} maxLength={80} onChange={(e) => setDraft({ ...draft, name: e.target.value })} className={inputClass} />}</Field>
            <Field label={t('dumps.anon.templateDescription')}>
              {(id) => <input id={id} value={draft.description} maxLength={500} onChange={(e) => setDraft({ ...draft, description: e.target.value })} className={inputClass} />}
            </Field>
            <RulesEditor rules={draft.rules} onChange={(rules) => setDraft({ ...draft, rules })} fakeKinds={kinds} />
            <ErrorNote message={error} />
          </div>
        )}
      </Modal>
    </div>
  )
}
