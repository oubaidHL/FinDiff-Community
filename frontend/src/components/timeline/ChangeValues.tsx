// SPDX-License-Identifier: AGPL-3.0-only

import { useTranslation } from 'react-i18next'
import type { DiffEvent } from '@/api/diffEvents'
import FieldList from '@/components/ui/FieldList'
import { diffFields, parseValues } from '@/lib/diffValues'

// The values of one change, with business labels where they exist (raw name on hover).
export default function ChangeValues({ event, columnLabels = {} }: { event: DiffEvent; columnLabels?: Record<string, string> }) {
  const { t } = useTranslation()
  const oldValues = parseValues(event.OldValuesJSON)
  const newValues = parseValues(event.NewValuesJSON)

  if (event.ChangeType !== 'UPDATE') {
    return <FieldList values={event.ChangeType === 'DELETE' ? oldValues : newValues} labels={columnLabels} />
  }
  return (
    <div className="text-xs">
      {diffFields(oldValues, newValues).map((f) => (
        <div key={f.key} className="flex gap-2 py-0.5">
          <span className="w-28 shrink-0 break-words text-muted-foreground sm:w-40" title={f.key}>
            {columnLabels[f.key] || f.key}
          </span>
          <span className="flex min-w-0 flex-wrap gap-x-2">
            <span className="sr-only">{t('diffTimeline.before')}</span>
            <span className="min-w-0 break-words text-diff-delete line-through">{f.oldValue}</span>
            <span aria-hidden="true" className="text-muted-foreground">→</span>
            <span className="sr-only">{t('diffTimeline.after')}</span>
            <span className="min-w-0 break-words text-diff-insert">{f.newValue}</span>
          </span>
        </div>
      ))}
    </div>
  )
}
