// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, type ReactNode } from 'react'

export default function PageHeader({ title, description, actions }: { title: string; description?: string; actions?: ReactNode }) {
  // Tells browser tabs, history entries and screen readers which page this is.
  useEffect(() => {
    document.title = `${title} · FinDiff`
    return () => {
      document.title = 'FinDiff'
    }
  }, [title])

  return (
    <div className="flex flex-col gap-3 border-b border-border px-4 py-4 lg:flex-row lg:items-start lg:justify-between md:px-8 md:py-6">
      <div className="min-w-0">
        <h1 className="text-lg font-semibold tracking-tight text-foreground">{title}</h1>
        {description && <p className="mt-1 text-sm text-muted-foreground">{description}</p>}
      </div>
      {/* Pages pass a flex row of controls; let it wrap instead of overflowing on narrow screens. */}
      {actions && <div className="min-w-0 max-w-full [&>div]:flex-wrap">{actions}</div>}
    </div>
  )
}
