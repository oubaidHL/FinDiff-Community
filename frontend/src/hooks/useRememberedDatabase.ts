// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import type { MonitoredDatabase } from '@/api/databases'
import { getRememberedDatabaseId, setRememberedDatabaseId } from '@/lib/rememberedDatabase'

// Initializes a page's selected-database state from the shared "last
// database I looked at" preference (falling back to the first available
// database if the remembered one no longer exists), and keeps that
// preference updated whenever the caller changes the selection — so
// switching pages and coming back doesn't reset the dropdown.
// `preferredId` (e.g. from a shared URL) wins over the remembered choice when
// it names a database that exists.
export function useRememberedDatabase(databases: MonitoredDatabase[], preferredId?: string): [string, (id: string) => void] {
  const [databaseId, setDatabaseIdState] = useState('')

  useEffect(() => {
    if (databases.length === 0 || databaseId) return
    const remembered = preferredId && databases.some((d) => d.id === preferredId) ? preferredId : getRememberedDatabaseId()
    const stillExists = remembered && databases.some((d) => d.id === remembered)
    setDatabaseIdState(stillExists ? remembered : databases[0].id)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [databases, databaseId])

  function setDatabaseId(id: string) {
    setDatabaseIdState(id)
    setRememberedDatabaseId(id)
  }

  return [databaseId, setDatabaseId]
}
