// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Sun, Moon, Monitor } from 'lucide-react'
import { applyTheme, getStoredTheme, type ThemePreference } from '@/theme'
import { cn } from '@/lib/utils'

const OPTIONS: { value: ThemePreference; icon: typeof Sun }[] = [
  { value: 'light', icon: Sun },
  { value: 'dark', icon: Moon },
  { value: 'system', icon: Monitor },
]

export default function ThemeSwitcher({ className }: { className?: string }) {
  const { t } = useTranslation()
  const [pref, setPref] = useState<ThemePreference>('system')

  useEffect(() => {
    setPref(getStoredTheme())
  }, [])

  function choose(value: ThemePreference) {
    setPref(value)
    applyTheme(value)
  }

  return (
    <div role="group" aria-label={t('settings.theme.label')} className={cn('flex items-center gap-0.5 rounded-md border border-border bg-background p-0.5', className)}>
      {OPTIONS.map(({ value, icon: Icon }) => (
        <button
          key={value}
          onClick={() => choose(value)}
          title={t(`settings.theme.${value}`)}
          aria-label={t(`settings.theme.${value}`)}
          aria-pressed={pref === value}
          className={cn(
            'flex items-center justify-center h-6 w-6 rounded transition-colors',
            pref === value ? 'bg-primary/10 text-primary' : 'text-muted-foreground hover:text-foreground',
          )}
        >
          <Icon size={13} />
        </button>
      ))}
    </div>
  )
}
