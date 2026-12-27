// SPDX-License-Identifier: AGPL-3.0-only

import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'

// "Nothing here yet", always with what to do next.
export default function EmptyState({ icon: Icon, title, body, children }: { icon: LucideIcon; title: string; body?: string; children?: ReactNode }) {
  return (
    <div className="rounded-lg border border-dashed border-border bg-card p-8 text-center md:p-10">
      <Icon className="mx-auto mb-3 text-muted-foreground" size={26} aria-hidden="true" />
      <p className="font-medium text-foreground">{title}</p>
      {body && <p className="mx-auto mt-1 max-w-md text-sm text-muted-foreground">{body}</p>}
      {children && <div className="mt-4 flex flex-wrap justify-center gap-2">{children}</div>}
    </div>
  )
}
