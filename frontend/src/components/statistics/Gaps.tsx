// SPDX-License-Identifier: AGPL-3.0-only

import { useTranslation } from 'react-i18next'
import { EyeOff } from 'lucide-react'
import type { StatsGap } from '@/api/statistics'
import CodeBlock from '@/components/ui/CodeBlock'

// What the login of FinDiff could not read, and what a DBA can run to change that.
export default function Gaps({ gaps }: { gaps: StatsGap[] }) {
  const { t } = useTranslation()
  if (gaps.length === 0) return null
  const grants = [...new Set(gaps.flatMap((g) => g.grants ?? []))]
  return (
    <section className="rounded-lg border border-border bg-card px-4 py-3" aria-labelledby="stats-gaps">
      <h2 id="stats-gaps" className="flex items-center gap-2 text-sm font-semibold text-foreground">
        <EyeOff size={15} className="text-diff-update" aria-hidden="true" />
        {t('statistics.gaps')}
      </h2>
      <ul className="mt-2 list-disc space-y-1 pl-5 text-sm text-foreground">
        {gaps.map((g) => (
          <li key={g.part} className="break-words">
            {t(`statistics.gap.${g.part}`, { defaultValue: g.part })}
            {!g.part.startsWith('truncated_') && (
              <span className="text-muted-foreground">
                {': '}
                {g.partial ? t('statistics.gapPartial') : t('statistics.gapNothing')}
                {!!g.views?.length && ` (${t('statistics.gapNoRight', { views: g.views.join(', ') })})`}
                {g.error && ` (${g.error})`}
              </span>
            )}
          </li>
        ))}
      </ul>
      {grants.length > 0 && (
        <details className="mt-3 text-sm">
          <summary className="cursor-pointer font-medium text-primary">{t('statistics.showGrants', { count: grants.length })}</summary>
          <p className="my-2 text-xs text-muted-foreground">{t('statistics.gapsHelp')}</p>
          <CodeBlock code={grants.join('\n')} language="sql" />
        </details>
      )}
    </section>
  )
}
