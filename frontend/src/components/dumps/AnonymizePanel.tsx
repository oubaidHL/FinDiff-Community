// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ShieldCheck } from 'lucide-react'
import { anonApi, anonReady, cleanAnon, type AnonPreview, type AnonTemplate, type AnonymizeOptions, type TablePlan } from '@/api/anonymize'
import { ApiError } from '@/api/client'
import { btnSecondary, ErrorNote } from './ui'
import RulesEditor from './RulesEditor'
import { useLatest } from '@/hooks/useLatest'
import { inputClass } from './ui'

// Lets an export hide personal data: choose a template, add rules, and check the result on real rows
// before anything is written. `tables` limits the review to the tables being exported.
export default function AnonymizePanel({
  databaseId,
  tables,
  value,
  onChange,
}: {
  databaseId: string
  tables?: string[]
  value: AnonymizeOptions | null
  onChange: (v: AnonymizeOptions | null) => void
}) {
  const { t } = useTranslation()
  const [templates, setTemplates] = useState<AnonTemplate[]>([])
  const [fakeKinds, setFakeKinds] = useState<string[]>([])
  const [plan, setPlan] = useState<TablePlan[] | null>(null)
  const [preview, setPreview] = useState<AnonPreview | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const on = value !== null

  useEffect(() => {
    if (!on) return
    anonApi
      .templates()
      .then((r) => {
        setTemplates(r.templates)
        setFakeKinds(r.fake_kinds)
      })
      .catch(() => setError(t('dumps.anon.loadFailed')))
  }, [on, t])

  // A change of rules makes an earlier review stale.
  const begin = useLatest()
  useEffect(() => {
    begin() // also one that is still on its way
    setBusy(false)
    setPlan(null)
    setPreview(null)
  }, [value, databaseId, begin])

  async function review() {
    if (!value || !databaseId) return
    const isLatest = begin()
    setBusy(true)
    setError(null)
    try {
      const p = await anonApi.plan(databaseId, cleanAnon(value), tables)
      if (!isLatest()) return
      setPlan(p)
      const first = p.find((x) => !x.error && x.columns.some((c) => c.action !== 'keep')) ?? p[0]
      if (!first) return
      const sample = await anonApi.preview(databaseId, cleanAnon(value), first.table)
      if (isLatest()) setPreview(sample)
    } catch (e) {
      if (isLatest()) setError(e instanceof ApiError ? e.message : t('dumps.anon.reviewFailed'))
    } finally {
      if (isLatest()) setBusy(false)
    }
  }

  async function showTable(table: string) {
    if (!value) return
    const isLatest = begin()
    setBusy(true)
    setError(null)
    try {
      const sample = await anonApi.preview(databaseId, cleanAnon(value), table)
      if (isLatest()) setPreview(sample)
    } catch (e) {
      if (isLatest()) setError(e instanceof ApiError ? e.message : t('dumps.anon.reviewFailed'))
    } finally {
      if (isLatest()) setBusy(false)
    }
  }

  const untouched = plan?.filter((p) => !p.error && p.columns.every((c) => c.action === 'keep')).map((p) => p.table) ?? []

  return (
    <div className="rounded-md border border-border p-3">
      <label className="flex items-start gap-2 text-sm font-medium">
        <input type="checkbox" className="mt-1" checked={on} onChange={(e) => onChange(e.target.checked ? { rules: [] } : null)} />
        <span>
          <span className="inline-flex items-center gap-1">
            <ShieldCheck size={15} aria-hidden="true" />
            {t('dumps.anon.title')}
          </span>
          <span className="block text-xs font-normal text-muted-foreground">{t('dumps.anon.intro')}</span>
        </span>
      </label>

      {on && value && (
        <div className="mt-3 space-y-3">
          <div>
            <label htmlFor="anon-template" className="mb-1.5 block text-xs font-medium text-muted-foreground">
              {t('dumps.anon.template')}
            </label>
            <select id="anon-template" className={inputClass} value={value.template_id ?? ''} onChange={(e) => onChange({ ...value, template_id: e.target.value || undefined })}>
              <option value="">{t('dumps.anon.noTemplate')}</option>
              {templates.map((tp) => (
                <option key={tp.id} value={tp.id}>
                  {tp.name}
                  {tp.builtin ? ` (${t('dumps.anon.builtin')})` : ''}
                </option>
              ))}
            </select>
            {value.template_id && <p className="mt-1 text-xs text-muted-foreground">{templates.find((x) => x.id === value.template_id)?.description}</p>}
          </div>

          <details open={!value.template_id}>
            <summary className="cursor-pointer text-xs font-medium text-muted-foreground">{t('dumps.anon.customRules')}</summary>
            <div className="mt-2">
              <RulesEditor rules={value.rules ?? []} onChange={(rules) => onChange({ ...value, rules })} fakeKinds={fakeKinds} />
            </div>
          </details>

          <div className="flex items-center gap-3">
            <button type="button" className={btnSecondary} disabled={busy || !databaseId || !anonReady(value)} onClick={review}>
              {busy ? t('dumps.anon.reviewing') : t('dumps.anon.review')}
            </button>
            {!anonReady(value) && <span className="text-xs text-diff-delete">{t('dumps.anon.needRules')}</span>}
          </div>
          <ErrorNote message={error} />

          {plan && (
            <div className="space-y-2 text-sm">
              {untouched.length > 0 && (
                <p role="status" className="rounded-md bg-diff-update-bg px-3 py-2 text-xs text-diff-update">
                  {t('dumps.anon.untouched', { tables: untouched.join(', ') })}
                </p>
              )}
              <ul className="max-h-40 divide-y divide-border overflow-auto rounded-md border border-border">
                {plan.map((p) => {
                  const hidden = p.columns.filter((c) => c.action !== 'keep')
                  return (
                    <li key={p.table} className="px-3 py-1.5">
                      <button type="button" className="font-medium underline-offset-2 hover:underline" onClick={() => showTable(p.table)}>
                        {p.table}
                      </button>
                      {p.error ? (
                        <span className="ml-2 text-xs text-diff-delete">{p.error}</span>
                      ) : (
                        <span className="ml-2 text-xs text-muted-foreground">
                          {hidden.length === 0 ? t('dumps.anon.nothingHidden') : hidden.map((c) => `${c.name} → ${t(`dumps.anon.actions.${c.action}`)}`).join(', ')}
                        </span>
                      )}
                    </li>
                  )
                })}
              </ul>
            </div>
          )}

          {preview && (
            <div className="space-y-1">
              <p className="text-xs font-medium text-muted-foreground">{t('dumps.anon.sample', { table: preview.table })}</p>
              {preview.note ? (
                <p className="text-xs text-muted-foreground">{preview.note}</p>
              ) : (
                <div className="overflow-auto rounded-md border border-border">
                  <table className="w-full text-xs">
                    <thead className="bg-muted text-left">
                      <tr>
                        {preview.columns.map((c) => (
                          <th key={c.name} scope="col" className="whitespace-nowrap px-2 py-1 font-medium">
                            {c.name}
                            {c.action !== 'keep' && <span className="ml-1 rounded bg-diff-update-bg px-1 text-diff-update">{t(`dumps.anon.actions.${c.action}`)}</span>}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border">
                      {preview.after.map((row, i) => (
                        <tr key={i}>
                          {row.map((v, j) => {
                            const changed = preview.columns[j].action !== 'keep'
                            return (
                              <td key={j} className="whitespace-nowrap px-2 py-1" title={changed ? `${t('dumps.anon.original')}: ${String(preview.before[i][j] ?? 'NULL')}` : undefined}>
                                {v === null ? <span className="text-muted-foreground">NULL</span> : String(v)}
                              </td>
                            )
                          })}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              <p className="text-xs text-muted-foreground">{t('dumps.anon.sampleHelp')}</p>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
