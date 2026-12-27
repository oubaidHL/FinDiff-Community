// SPDX-License-Identifier: AGPL-3.0-only

import { Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { emptyRule, type AnonAction, type AnonRule } from '@/api/anonymize'
import { btnSecondary, inputClass } from './ui'

const ACTIONS: AnonAction[] = ['fake', 'hash', 'mask', 'null', 'fixed', 'keep']

// One row per rule. Rules are tried top to bottom and the first match wins, so a "keep" row can exempt a column.
export default function RulesEditor({ rules, onChange, fakeKinds }: { rules: AnonRule[]; onChange: (r: AnonRule[]) => void; fakeKinds: string[] }) {
  const { t } = useTranslation()
  const set = (i: number, patch: Partial<AnonRule>) => onChange(rules.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  const move = (i: number, d: -1 | 1) => {
    const j = i + d
    if (j < 0 || j >= rules.length) return
    const next = [...rules]
    ;[next[i], next[j]] = [next[j], next[i]]
    onChange(next)
  }
  return (
    <div className="space-y-2">
      {rules.length === 0 && <p className="text-sm text-muted-foreground">{t('dumps.anon.noRules')}</p>}
      {rules.map((r, i) => (
        <div key={i} className="grid grid-cols-2 gap-2 rounded-md border border-border p-2 sm:grid-cols-[1fr_1fr_8rem_1fr_auto]">
          <input aria-label={t('dumps.anon.tablePattern')} placeholder={t('dumps.anon.tablePlaceholder')} value={r.table} onChange={(e) => set(i, { table: e.target.value })} className={inputClass} />
          <input aria-label={t('dumps.anon.columnPattern')} placeholder={t('dumps.anon.columnPlaceholder')} value={r.column} onChange={(e) => set(i, { column: e.target.value })} className={inputClass} />
          <select aria-label={t('dumps.anon.action')} value={r.action} onChange={(e) => set(i, { action: e.target.value as AnonAction })} className={inputClass}>
            {ACTIONS.map((a) => (
              <option key={a} value={a}>
                {t(`dumps.anon.actions.${a}`)}
              </option>
            ))}
          </select>
          <div className="col-span-2 sm:col-span-1">
            {r.action === 'fake' && (
              <select aria-label={t('dumps.anon.kind')} value={r.kind ?? ''} onChange={(e) => set(i, { kind: e.target.value })} className={inputClass}>
                <option value="" disabled>
                  {t('dumps.anon.kind')}
                </option>
                {fakeKinds.map((k) => (
                  <option key={k} value={k}>
                    {t(`dumps.anon.kinds.${k}`, k)}
                  </option>
                ))}
              </select>
            )}
            {r.action === 'mask' && (
              <input aria-label={t('dumps.anon.keepLast')} type="number" min={0} max={32} placeholder={t('dumps.anon.keepLast')} value={r.keep ?? 0} onChange={(e) => set(i, { keep: Number(e.target.value) })} className={inputClass} />
            )}
            {r.action === 'fixed' && <input aria-label={t('dumps.anon.fixedValue')} placeholder={t('dumps.anon.fixedValue')} value={r.value ?? ''} onChange={(e) => set(i, { value: e.target.value })} className={inputClass} />}
          </div>
          <div className="col-span-2 flex items-center justify-end gap-1 sm:col-span-1">
            <button type="button" className="rounded px-1.5 text-muted-foreground hover:bg-muted" aria-label={t('dumps.anon.moveUp')} onClick={() => move(i, -1)} disabled={i === 0}>
              ↑
            </button>
            <button type="button" className="rounded px-1.5 text-muted-foreground hover:bg-muted" aria-label={t('dumps.anon.moveDown')} onClick={() => move(i, 1)} disabled={i === rules.length - 1}>
              ↓
            </button>
            <button type="button" className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-diff-delete" aria-label={t('dumps.anon.removeRule')} onClick={() => onChange(rules.filter((_, j) => j !== i))}>
              <Trash2 size={15} />
            </button>
          </div>
        </div>
      ))}
      <button type="button" className={`${btnSecondary} inline-flex items-center gap-1`} onClick={() => onChange([...rules, emptyRule()])}>
        <Plus size={14} aria-hidden="true" />
        {t('dumps.anon.addRule')}
      </button>
      <p className="text-xs text-muted-foreground">{t('dumps.anon.rulesHelp')}</p>
    </div>
  )
}
