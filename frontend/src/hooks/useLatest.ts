// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useRef } from 'react'

// For requests whose answers may arrive in another order than they were asked:
//   const isLatest = begin()
//   const result = await api.get(...)
//   if (!isLatest()) return // the user has already chosen something else
export function useLatest() {
  const current = useRef(0)
  return useCallback(() => {
    const mine = ++current.current
    return () => current.current === mine
  }, [])
}
