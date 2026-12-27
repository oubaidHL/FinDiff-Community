// SPDX-License-Identifier: AGPL-3.0-only

import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Database, Table2, History, GitCompare, Sparkles, Settings, type LucideIcon } from 'lucide-react'
import { useDialogFocus } from '@/hooks/useDialogFocus'
import { cn } from '@/lib/utils'

interface Step {
  icon: LucideIcon
  titleKey: string
  descKey: string
}

const STEPS: Step[] = [
  { icon: Database, titleKey: 'onboarding.step1Title', descKey: 'onboarding.step1Desc' },
  { icon: Table2, titleKey: 'onboarding.step2Title', descKey: 'onboarding.step2Desc' },
  { icon: History, titleKey: 'onboarding.step3Title', descKey: 'onboarding.step3Desc' },
  { icon: GitCompare, titleKey: 'onboarding.step4Title', descKey: 'onboarding.step4Desc' },
  { icon: Sparkles, titleKey: 'onboarding.step5Title', descKey: 'onboarding.step5Desc' },
  { icon: Settings, titleKey: 'onboarding.step6Title', descKey: 'onboarding.step6Desc' },
]

export default function OnboardingTour({ onDone }: { onDone: () => void }) {
  const { t } = useTranslation()
  const [step, setStep] = useState(0)
  const dialogRef = useRef<HTMLDivElement>(null)
  const titleId = useId()
  useDialogFocus(true, dialogRef, onDone)
  const isLast = step === STEPS.length - 1
  const current = STEPS[step]
  const Icon = current.icon

  return (
    <div className="fixed inset-0 z-[200] flex items-center justify-center bg-black/50 px-4">
      <div ref={dialogRef} role="dialog" aria-modal="true" aria-labelledby={titleId} tabIndex={-1} className="w-full max-w-md rounded-lg outline-none border border-border bg-card shadow-2xl">
        <div className="flex items-center justify-between px-5 pt-5">
          <div className="flex items-center gap-1" aria-hidden="true">
            <span className="h-2 w-2 rounded-full bg-diff-insert" />
            <span className="h-2 w-2 rounded-full bg-diff-update" />
            <span className="h-2 w-2 rounded-full bg-diff-delete" />
          </div>
          <button onClick={onDone} className="text-xs font-medium text-muted-foreground hover:text-foreground">
            {t('common.skip')}
          </button>
        </div>

        <div className="px-4 md:px-8 py-8 text-center">
          <div className="mx-auto mb-4 flex h-12 w-12 items-center justify-center rounded-full bg-primary/10 text-primary">
            <Icon size={22} strokeWidth={1.75} />
          </div>
          <h2 id={titleId} className="mb-2 text-base font-semibold text-foreground">{t(current.titleKey)}</h2>
          <p aria-live="polite" className="text-sm leading-relaxed text-muted-foreground">{t(current.descKey)}</p>
        </div>

        <div className="flex items-center justify-between border-t border-border px-5 py-4">
          <div className="flex items-center gap-1.5">
            <span className="sr-only">{t('onboarding.progress', { step: step + 1, total: STEPS.length })}</span>
            {STEPS.map((_, i) => (
              <span key={i} className={cn('h-1.5 w-1.5 rounded-full', i === step ? 'bg-primary' : 'bg-muted-foreground/40')} />
            ))}
          </div>
          <div className="flex items-center gap-2">
            {step > 0 && (
              <button onClick={() => setStep((s) => s - 1)} className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted">
                {t('common.back')}
              </button>
            )}
            <button
              data-autofocus
              onClick={() => (isLast ? onDone() : setStep((s) => s + 1))}
              className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90"
            >
              {isLast ? t('common.getStarted') : t('common.next')}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}
