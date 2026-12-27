// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useMemo } from 'react'
import { useSearchParams } from 'react-router-dom'

// Keeps a flat, all-string filter object in the URL query string so a
// filtered view can be bookmarked or shared. Empty values are omitted from the
// URL, unknown params are left untouched, and updates use `replace` so typing
// in a filter box doesn't flood the browser's back-button history.
export function useUrlFilters<T extends Record<string, string>>(empty: T): [T, (patch: Partial<T>) => void] {
  const [params, setParams] = useSearchParams()

  const filters = useMemo(() => {
    const out = { ...empty }
    for (const key of Object.keys(empty) as (keyof T)[]) {
      const v = params.get(String(key))
      if (v !== null) out[key] = v as T[keyof T]
    }
    return out
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [params])

  const update = useCallback(
    (patch: Partial<T>) => {
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          for (const [key, value] of Object.entries(patch)) {
            if (value) next.set(key, value as string)
            else next.delete(key)
          }
          return next
        },
        { replace: true },
      )
    },
    [setParams],
  )

  return [filters, update]
}
